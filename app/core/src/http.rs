//! The app's one HTTP exchange with the spiffa server: a GET over plain TCP.

use crate::watch::Health;

/// A parsed answer: its status and the bytes after the head.
#[derive(Debug, PartialEq, Eq)]
pub struct Response<'a> {
    pub status: u16,
    pub body: &'a [u8],
}

/// The most header lines an answer may have; Spiffa's have about ten.
const MAX_HEADERS: usize = 64;

/// A GET for `path` on 127.0.0.1:`port`. HTTP/1.0 with `Connection: close`,
/// so the answer ends when the server closes, and no `Accept-Encoding`, so the
/// body comes as it is.
pub fn request(path: &str, port: u16) -> Vec<u8> {
    format!("GET {path} HTTP/1.0\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n")
        .into_bytes()
}

/// Parses a whole answer, or `None` when its head is cut short or not HTTP.
pub fn parse(raw: &[u8]) -> Option<Response<'_>> {
    let mut headers = [httparse::EMPTY_HEADER; MAX_HEADERS];
    let mut response = httparse::Response::new(&mut headers);
    match response.parse(raw) {
        Ok(httparse::Status::Complete(head)) => Some(Response {
            status: response.code?,
            body: &raw[head..],
        }),
        _ => None,
    }
}

/// What an answer to `GET /api/health`, its status and body, tells: `Up` by a
/// 200 with `"ok": true`, `Starting` by a 503 with `"starting": true`, and
/// `Down` by any other, or by none.
pub fn health(answer: Option<(u16, &[u8])>) -> Health {
    let Some((status, body)) = answer else {
        return Health::Down;
    };
    let says = |key: &str| {
        serde_json::from_slice::<serde_json::Value>(body).is_ok_and(|health| health[key] == true)
    };
    match status {
        200 if says("ok") => Health::Up,
        503 if says("starting") => Health::Starting,
        _ => Health::Down,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn request_has_host_and_no_encoding() {
        let request = String::from_utf8(request("/api/health", 8110)).unwrap();
        assert_eq!(
            request,
            "GET /api/health HTTP/1.0\r\nHost: 127.0.0.1:8110\r\nConnection: close\r\n\r\n"
        );
        assert!(!request.to_ascii_lowercase().contains("accept-encoding"));
    }

    #[test]
    fn parses_http10_answer() {
        let raw = b"HTTP/1.0 200 OK\r\nContent-Type: application/json\r\nCache-Control: no-store\r\n\r\n{\"ok\":true}";
        let response = parse(raw).unwrap();
        assert_eq!(response.status, 200);
        assert_eq!(response.body, b"{\"ok\":true}");

        let raw = b"HTTP/1.1 503 Service Unavailable\r\n\r\n";
        let response = parse(raw).unwrap();
        assert_eq!(response.status, 503);
        assert_eq!(response.body, b"");
    }

    #[test]
    fn refuses_truncated_head() {
        assert!(parse(b"").is_none());
        assert!(parse(b"HTTP/1.0 200 OK\r\nContent-Type: appl").is_none());
        assert!(parse(b"HTTP/1.0 200 OK\r\n").is_none());
        assert!(parse(b"not http at all\r\n\r\n").is_none());
    }

    #[test]
    fn health_is_up_only_with_ok_true() {
        let up = |body: &[u8]| health(Some((200, body))) == Health::Up;
        assert!(up(br#"{"ok":true}"#));
        assert!(up(br#"{"ok":true,"version":"0.9.0"}"#));
        assert!(!up(br#"{"ok":false}"#));
        assert!(!up(b"{}"));
        assert!(!up(b"<html>offline</html>"));
        assert!(!up(br#"{"ok":"true"}"#));
        assert_eq!(health(Some((503, br#"{"ok":true}"#))), Health::Down);
        assert_eq!(health(None), Health::Down);
    }

    #[test]
    fn health_tells_a_server_that_starts() {
        // What the server answers until it is ready, also while it migrates.
        let starting = br#"{"ok":false,"starting":true,"migrating":true,"version":"0.9.0"}"#;
        assert_eq!(health(Some((503, starting))), Health::Starting);
        assert_eq!(health(Some((500, starting))), Health::Down);
        assert_eq!(
            health(Some((503, br#"{"error":"unavailable"}"#))),
            Health::Down
        );
        assert_eq!(health(Some((503, b"busy"))), Health::Down);
    }
}
