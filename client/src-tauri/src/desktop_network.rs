// The packaged WebView gets exactly one configured API origin and its WS
// equivalent. A pinned origin uses only its local verifying bridge.
use crate::{config, server_tls};
use std::{borrow::Cow, time::Instant};
use tauri::{http, Manager, Url};

pub(crate) fn endpoint(raw: &str) -> Result<Url, String> {
    let url = Url::parse(raw).map_err(|_| "invalid_server_address")?;
    let host = url.host_str().ok_or("invalid_server_address")?;
    if !matches!(url.scheme(), "http" | "https")
        || !url.username().is_empty()
        || url.password().is_some()
        || url.query().is_some()
        || url.fragment().is_some()
        || url.port() == Some(0)
        || !host
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b".-[]:".contains(&b))
    {
        return Err("invalid_server_address".into());
    }
    Ok(url)
}

fn scope(policy: &str, raw: &str) -> Result<String, String> {
    let url = endpoint(raw)?;
    let api = url.origin().ascii_serialization();
    let ws = api.replacen("http", "ws", 1);
    Ok(policy.replacen("connect-src ", &format!("connect-src {api} {ws} "), 1))
}

pub fn policy(
    app: tauri::AppHandle,
) -> impl Fn(http::Request<Vec<u8>>, &mut http::Response<Cow<'static, [u8]>>) {
    move |_, response| {
        use http::header::CONTENT_SECURITY_POLICY;
        let Some(old) = response
            .headers()
            .get(CONTENT_SECURITY_POLICY)
            .and_then(|v| v.to_str().ok())
        else {
            return;
        };
        let cfg = config::load_host_config();
        let state = app
            .state::<server_tls::PinnedServerBridge>()
            .state_for(&cfg);
        let origin = if state.certificate_sha256.is_some() {
            let Some(base) = state.proxy_base_url else {
                return;
            };
            base
        } else {
            state.server_url
        };
        let Ok(next) = scope(old, &origin) else {
            return;
        };
        if let Ok(value) = http::HeaderValue::from_str(&next) {
            response
                .headers_mut()
                .insert(CONTENT_SECURITY_POLICY, value);
        }
    }
}

// A server being edited is outside the active CSP. Only allow a bounded
// unauthenticated health request, with redirects disabled and pins respected.
#[tauri::command]
pub async fn test_server_health(url: String) -> Result<serde_json::Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let url = endpoint(&url)?;
        let raw = url.as_str().trim_end_matches('/');
        if let Some(pin) = config::server_pin(&config::load_host_config(), raw) {
            return server_tls::check_pinned_server_health(raw, &pin);
        }
        let start = Instant::now();
        let response = crate::updater::receipt_agent(false)?
            .get(format!("{raw}/api/health"))
            .header("Accept", "application/json")
            .call()
            .map_err(|_| "connection_failed")?;
        server_tls::parse_health_response(response, start)
    })
    .await
    .map_err(|e| e.to_string())?
}

#[test]
fn csp_uses_only_the_origin_and_preserves_tauri_hashes() {
    let csp = "script-src 'self' 'sha256-example'; connect-src 'self' ipc: http://ipc.localhost";
    assert_eq!(scope(csp,"https://Desk.Example:7443/base/path").unwrap(),
        "script-src 'self' 'sha256-example'; connect-src https://desk.example:7443 wss://desk.example:7443 'self' ipc: http://ipc.localhost");
    assert!(scope(csp, "http://127.0.0.1:33912/private")
        .unwrap()
        .contains("http://127.0.0.1:33912 ws://127.0.0.1:33912 "));
    assert!(scope(csp, "https://[::1]:8443")
        .unwrap()
        .contains("wss://[::1]:8443"));
    for bad in [
        "file:///tmp/x",
        "https://*.example",
        "https://host;extra",
        "https://u:p@host",
    ] {
        assert!(scope(csp, bad).is_err());
    }
}
