//! Bounded, single-request HTTP input for the two loopback listeners.
use std::io::Read;
use ureq_proto::http::{header, Request};
use ureq_proto::parser::try_parse_request;

pub(crate) struct LocalRequest {
    pub head: Request<()>,
    pub content_len: usize,
    // TCP may deliver the first bytes of the payload together with the headers.
    pub prefix: Vec<u8>,
}

impl LocalRequest {
    pub fn read(reader: &mut impl Read, max_head: usize) -> Option<Self> {
        let mut buf = Vec::with_capacity(2048);
        let mut chunk = [0; 4096];
        while buf.len() < max_head {
            let capacity = chunk.len().min(max_head - buf.len());
            let n = reader.read(&mut chunk[..capacity]).ok()?;
            if n == 0 {
                return None;
            }
            buf.extend_from_slice(&chunk[..n]);
            if let Some(request) = Self::parse(&mut buf).ok()? {
                return Some(request);
            }
        }
        None
    }

    pub async fn read_async(
        reader: &mut (impl tokio::io::AsyncRead + Unpin),
        max_head: usize,
    ) -> Option<Self> {
        use tokio::io::AsyncReadExt;
        let mut buf = Vec::with_capacity(2048);
        let mut chunk = [0; 4096];
        while buf.len() < max_head {
            let capacity = chunk.len().min(max_head - buf.len());
            let n = reader.read(&mut chunk[..capacity]).await.ok()?;
            if n == 0 {
                return None;
            }
            buf.extend_from_slice(&chunk[..n]);
            if let Some(request) = Self::parse(&mut buf).ok()? {
                return Some(request);
            }
        }
        None
    }

    fn parse(buf: &mut Vec<u8>) -> Result<Option<Self>, ()> {
        let Some((used, head)) = try_parse_request::<128>(buf).map_err(|_| ())? else {
            return Ok(None);
        };
        // Local clients send origin-form targets and fixed-length bodies.
        // Reject ambiguous framing before forwarding anything upstream.
        let headers = head.headers();
        if head.uri().authority().is_some()
            || !head.uri().path().starts_with('/')
            || headers.contains_key(header::TRANSFER_ENCODING)
            || headers.get_all(header::CONTENT_LENGTH).iter().count() > 1
        {
            return Err(());
        }
        let content_len = match headers.get(header::CONTENT_LENGTH) {
            Some(value) => {
                let digits = value.to_str().map_err(|_| ())?;
                if !digits.bytes().all(|b| b.is_ascii_digit()) {
                    return Err(());
                }
                digits.parse().map_err(|_| ())?
            }
            None => 0,
        };
        Ok(Some(Self {
            head,
            content_len,
            prefix: buf.split_off(used),
        }))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn handles_fragmented_headers_and_preserves_payload_prefix() {
        let mut reader =
            (&b"POST /path?name=a HTTP/1.1\r\nContent-Len"[..]).chain(&b"gth: 5\r\n\r\nhello"[..]);
        let request = LocalRequest::read(&mut reader, 128).unwrap();
        assert_eq!(request.head.uri(), "/path?name=a");
        assert_eq!(request.content_len, 5);
        assert_eq!(request.prefix, b"hello");
    }

    #[test]
    fn rejects_oversized_headers_and_ambiguous_lengths() {
        let mut header = &b"GET / HTTP/1.1\r\nHost: local\r\n\r\n"[..];
        assert!(LocalRequest::read(&mut header, 24).is_none());
        for headers in [
            "Content-Length: -1",
            "Content-Length: 2\r\nContent-Length: 4",
            "Content-Length: 4\r\nTransfer-Encoding: chunked",
        ] {
            let request = format!("POST / HTTP/1.1\r\n{headers}\r\n\r\n");
            assert!(LocalRequest::read(&mut request.as_bytes(), 256).is_none());
        }
    }
}
