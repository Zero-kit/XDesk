use super::{verify_leaf, HttpsOrigin, CONNECT_TIMEOUT, IO_TIMEOUT, MAX_HTTP_HEAD_BYTES};
use http_body_util::{combinators::UnsyncBoxBody, BodyExt, Empty};
use hyper::body::{Body, Bytes, Frame, Incoming, SizeHint};
use hyper::header::{
    HeaderMap, HeaderValue, CONNECTION, HOST, PROXY_AUTHENTICATE, PROXY_AUTHORIZATION, TE, TRAILER,
    TRANSFER_ENCODING, UPGRADE,
};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::upgrade::{self, OnUpgrade};
use hyper::{Method, Request, Response, StatusCode, Uri, Version};
use hyper_util::client::legacy::{
    connect::{Connected, Connection},
    Client,
};
use hyper_util::rt::{TokioExecutor, TokioIo, TokioTimer};
use std::convert::Infallible;
use std::future::Future;
use std::io;
use std::net::TcpListener;
use std::pin::Pin;
use std::sync::Arc;
use std::task::{Context, Poll};
use std::time::Duration;
use tokio::io::{self as tokio_io, AsyncRead, AsyncWrite, ReadBuf};
use tokio::net::TcpStream;
use tokio::sync::{mpsc, watch, Semaphore};
use tokio::time::{sleep, timeout, Sleep};
use tower_service::Service;

const HTTP_IDLE_TIMEOUT: Duration = Duration::from_secs(60);
const MAX_BRIDGE_CONNECTIONS: usize = 64;

type ResponseBody = UnsyncBoxBody<Bytes, io::Error>;

#[derive(Clone)]
pub(super) struct BridgeTarget {
    pub(super) origin: HttpsOrigin,
    pub(super) fingerprint: String,
    pub(super) prefix: String,
    http: Client<PinnedConnector, IdleBody>,
}

impl BridgeTarget {
    pub(super) fn new(
        origin: HttpsOrigin,
        fingerprint: String,
        prefix: String,
    ) -> Result<Self, String> {
        let tls = native_tls::TlsConnector::builder()
            .danger_accept_invalid_certs(true)
            .danger_accept_invalid_hostnames(true)
            .build()
            .map_err(|e| e.to_string())?;
        let connector = PinnedConnector {
            origin: origin.clone(),
            fingerprint: fingerprint.clone(),
            tls: tls.into(),
        };
        // A pool belongs to one exact origin and pin. Configuration changes
        // retire both the capability and its pool.
        let http = Client::builder(TokioExecutor::new())
            .pool_timer(TokioTimer::new())
            .pool_idle_timeout(Duration::from_secs(45))
            .pool_max_idle_per_host(4)
            .build(connector);
        Ok(Self {
            origin,
            fingerprint,
            prefix,
            http,
        })
    }
}

#[derive(Clone)]
struct PinnedConnector {
    origin: HttpsOrigin,
    fingerprint: String,
    tls: tokio_native_tls::TlsConnector,
}

impl Service<Uri> for PinnedConnector {
    type Response = TokioIo<PinnedStream>;
    type Error = io::Error;
    type Future = Pin<Box<dyn Future<Output = io::Result<Self::Response>> + Send>>;

    fn poll_ready(&mut self, _: &mut Context<'_>) -> Poll<io::Result<()>> {
        Poll::Ready(Ok(()))
    }

    fn call(&mut self, uri: Uri) -> Self::Future {
        let connector = self.clone();
        Box::pin(async move {
            let origin = &connector.origin;
            if uri.scheme_str() != Some("https")
                || uri.authority().map(|value| value.as_str()) != Some(origin.host_header.as_str())
            {
                return Err(io::Error::other("invalid upstream origin"));
            }
            let socket = timeout(
                CONNECT_TIMEOUT,
                TcpStream::connect((origin.host.as_str(), origin.port)),
            )
            .await??;
            socket.set_nodelay(true)?;
            let stream = timeout(IO_TIMEOUT, connector.tls.connect(&origin.host, socket))
                .await?
                .map_err(io::Error::other)?;
            let certificate = stream
                .get_ref()
                .peer_certificate()
                .map_err(io::Error::other)?
                .ok_or_else(|| io::Error::other("missing_peer_certificate"))?;
            // Hyper cannot write HTTP bytes until this exact connection passes the pin.
            verify_leaf(
                &certificate.to_der().map_err(io::Error::other)?,
                &connector.fingerprint,
            )?;
            Ok(TokioIo::new(PinnedStream(stream)))
        })
    }
}

struct PinnedStream(tokio_native_tls::TlsStream<TcpStream>);

impl Connection for PinnedStream {
    fn connected(&self) -> Connected {
        Connected::new()
    }
}

impl AsyncRead for PinnedStream {
    fn poll_read(
        self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.get_mut().0).poll_read(cx, buf)
    }
}

impl AsyncWrite for PinnedStream {
    fn poll_write(
        self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        bytes: &[u8],
    ) -> Poll<io::Result<usize>> {
        Pin::new(&mut self.get_mut().0).poll_write(cx, bytes)
    }

    fn poll_flush(self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.get_mut().0).poll_flush(cx)
    }

    fn poll_shutdown(self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.get_mut().0).poll_shutdown(cx)
    }
}

struct IdleBody {
    incoming: Incoming,
    idle: Option<Pin<Box<Sleep>>>,
}

impl IdleBody {
    fn new(incoming: Incoming) -> Self {
        Self {
            incoming,
            idle: None,
        }
    }
}

impl Body for IdleBody {
    type Data = Bytes;
    type Error = io::Error;

    fn poll_frame(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
    ) -> Poll<Option<Result<Frame<Bytes>, io::Error>>> {
        match Pin::new(&mut self.incoming).poll_frame(cx) {
            Poll::Ready(frame) => {
                self.idle = None;
                Poll::Ready(frame.map(|result| result.map_err(io::Error::other)))
            }
            Poll::Pending => {
                let idle = self
                    .idle
                    .get_or_insert_with(|| Box::pin(sleep(HTTP_IDLE_TIMEOUT)));
                if idle.as_mut().poll(cx).is_ready() {
                    return Poll::Ready(Some(Err(io::ErrorKind::TimedOut.into())));
                }
                Poll::Pending
            }
        }
    }

    fn is_end_stream(&self) -> bool {
        self.incoming.is_end_stream()
    }

    fn size_hint(&self) -> SizeHint {
        self.incoming.size_hint()
    }
}

pub(super) async fn serve_bridge(
    listener: TcpListener,
    mut target: watch::Receiver<Option<BridgeTarget>>,
) {
    let Ok(listener) = tokio::net::TcpListener::from_std(listener) else {
        return;
    };
    let capacity = Arc::new(Semaphore::new(MAX_BRIDGE_CONNECTIONS));
    loop {
        tokio::select! {
            // Close the listener when the app releases this bridge.
            changed = target.changed() => { if changed.is_err() { break; } }
            accepted = listener.accept() => {
                let Ok((client, _)) = accepted else { break };
                let Ok(permit) = Arc::clone(&capacity).try_acquire_owned() else { continue };
                let mut config = target.clone();
                let current = config.borrow_and_update().clone();
                tokio::spawn(async move {
                    let _permit = permit;
                    tokio::select! {
                        _ = config.changed() => {}
                        _ = handle_connection(client, current) => {}
                    }
                });
            }
        }
    }
}

fn is_websocket(headers: &HeaderMap) -> bool {
    headers
        .get(UPGRADE)
        .is_some_and(|value| value.as_bytes().eq_ignore_ascii_case(b"websocket"))
        && headers.get_all(CONNECTION).iter().any(|value| {
            value.to_str().is_ok_and(|value| {
                value
                    .split(',')
                    .any(|token| token.trim().eq_ignore_ascii_case("upgrade"))
            })
        })
}

fn clear_hop_headers(headers: &mut HeaderMap, websocket: bool) {
    let names: Vec<_> = headers
        .get_all(CONNECTION)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split(','))
        .filter_map(|name| hyper::header::HeaderName::from_bytes(name.trim().as_bytes()).ok())
        .collect();
    for name in names {
        headers.remove(name);
    }
    for name in [
        CONNECTION,
        PROXY_AUTHENTICATE,
        PROXY_AUTHORIZATION,
        TE,
        TRAILER,
        TRANSFER_ENCODING,
        UPGRADE,
    ] {
        headers.remove(name);
    }
    headers.remove("keep-alive");
    headers.remove("proxy-connection");
    if websocket {
        headers.insert(CONNECTION, HeaderValue::from_static("upgrade"));
        headers.insert(UPGRADE, HeaderValue::from_static("websocket"));
    }
}

fn upstream_uri(uri: &Uri, target: &BridgeTarget) -> Option<Uri> {
    if uri.scheme().is_some() || uri.authority().is_some() {
        return None;
    }
    let path = uri
        .path_and_query()?
        .as_str()
        .strip_prefix(&target.prefix)?;
    if !path.starts_with('/') || path.starts_with("//") {
        return None;
    }
    Uri::builder()
        .scheme("https")
        .authority(target.origin.host_header.as_str())
        .path_and_query(path)
        .build()
        .ok()
}

fn reject(status: StatusCode) -> Response<ResponseBody> {
    let mut response = Response::new(Empty::new().map_err(|never| match never {}).boxed_unsync());
    *response.status_mut() = status;
    response
}

async fn forward(
    mut request: Request<Incoming>,
    target: Option<BridgeTarget>,
    upgrades: mpsc::Sender<(OnUpgrade, OnUpgrade)>,
) -> Result<Response<ResponseBody>, Infallible> {
    let Some((target, uri)) =
        target.and_then(|target| upstream_uri(request.uri(), &target).map(|uri| (target, uri)))
    else {
        return Ok(reject(StatusCode::NOT_FOUND));
    };
    if request.method() == Method::CONNECT {
        return Ok(reject(StatusCode::METHOD_NOT_ALLOWED));
    }
    let websocket = request.method() == Method::GET && is_websocket(request.headers());
    let downstream = websocket.then(|| upgrade::on(&mut request));
    clear_hop_headers(request.headers_mut(), websocket);
    request.headers_mut().remove(HOST);
    *request.uri_mut() = uri;
    *request.version_mut() = Version::HTTP_11;
    let header_timeout = if websocket {
        IO_TIMEOUT
    } else {
        HTTP_IDLE_TIMEOUT
    };
    let upstream = timeout(
        header_timeout,
        target.http.request(request.map(IdleBody::new)),
    )
    .await;
    let mut response = match upstream {
        Ok(Ok(response)) => response,
        Ok(Err(error)) => {
            if websocket {
                eprintln!(
                    "[server-tls] websocket bridge upstream request failed connecting={}",
                    error.is_connect()
                );
            }
            return Ok(reject(StatusCode::BAD_GATEWAY));
        }
        Err(_) => {
            if websocket {
                eprintln!("[server-tls] websocket bridge upstream request timed out");
            }
            return Ok(reject(StatusCode::GATEWAY_TIMEOUT));
        }
    };
    let switching = response.status() == StatusCode::SWITCHING_PROTOCOLS;
    if switching {
        let Some(downstream) = downstream.filter(|_| is_websocket(response.headers())) else {
            return Ok(reject(StatusCode::BAD_GATEWAY));
        };
        if upgrades
            .try_send((downstream, upgrade::on(&mut response)))
            .is_err()
        {
            return Ok(reject(StatusCode::BAD_GATEWAY));
        }
    }
    clear_hop_headers(response.headers_mut(), switching);
    Ok(response.map(|body| IdleBody::new(body).boxed_unsync()))
}

async fn handle_connection(client: TcpStream, target: Option<BridgeTarget>) -> io::Result<()> {
    client.set_nodelay(true)?;
    let (upgrades, mut receive) = mpsc::channel(1);
    let service = service_fn(move |request| forward(request, target.clone(), upgrades.clone()));
    // Idle WebView sockets must not hold the listener's connection permits.
    // HTTPS reuse happens in the upstream pool, independently of this socket.
    let connection = http1::Builder::new()
        .keep_alive(false)
        .timer(TokioTimer::new())
        .header_read_timeout(IO_TIMEOUT)
        .max_buf_size(MAX_HTTP_HEAD_BYTES)
        .max_headers(128)
        .serve_connection(TokioIo::new(client), service)
        .with_upgrades();
    tokio::try_join!(
        async move { connection.await.map_err(io::Error::other) },
        async {
            if let Some((downstream, upstream)) = receive.recv().await {
                let (downstream, upstream) =
                    timeout(IO_TIMEOUT, async { tokio::try_join!(downstream, upstream) })
                        .await?
                        .map_err(io::Error::other)?;
                tokio_io::copy_bidirectional(
                    &mut TokioIo::new(downstream),
                    &mut TokioIo::new(upstream),
                )
                .await
                .map_err(|error| {
                    eprintln!(
                        "[server-tls] websocket bridge forwarding failed kind={:?}",
                        error.kind()
                    );
                    error
                })?;
            }
            Ok(())
        }
    )?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::server_tls::parse_https_origin;

    #[test]
    fn forwards_only_origin_form_paths_with_the_current_capability() {
        let target = BridgeTarget::new(
            parse_https_origin("https://desk.home:8443/base").unwrap(),
            "AB".repeat(32),
            "/_bridge/active".into(),
        )
        .unwrap();
        let uri = "/_bridge/active/base/ws?ticket=fixture".parse().unwrap();
        assert_eq!(
            upstream_uri(&uri, &target).unwrap().to_string(),
            "https://desk.home:8443/base/ws?ticket=fixture"
        );
        for path in [
            "/_bridge/retired/base/ws",
            "/_bridge/active-other/base/ws",
            "/_bridge/active//other.test/ws",
            "http://localhost/_bridge/active/base/ws",
        ] {
            assert!(upstream_uri(&path.parse().unwrap(), &target).is_none());
        }
    }

    #[test]
    fn removes_hop_headers_and_preserves_a_websocket_handshake() {
        let mut headers = HeaderMap::new();
        headers.insert(
            CONNECTION,
            HeaderValue::from_static("Keep-Alive, X-Hop, Upgrade"),
        );
        headers.insert(UPGRADE, HeaderValue::from_static("WebSocket"));
        headers.insert("x-hop", HeaderValue::from_static("local"));
        headers.insert("sec-websocket-key", HeaderValue::from_static("fixture"));
        assert!(is_websocket(&headers));
        clear_hop_headers(&mut headers, true);
        assert_eq!(headers[CONNECTION], "upgrade");
        assert_eq!(headers[UPGRADE], "websocket");
        assert_eq!(headers["sec-websocket-key"], "fixture");
        assert!(!headers.contains_key("x-hop"));
        clear_hop_headers(&mut headers, false);
        assert!(!headers.contains_key(CONNECTION));
        assert!(!headers.contains_key(UPGRADE));
    }
}
