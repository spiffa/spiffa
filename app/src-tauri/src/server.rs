//! Asking the spiffa server on this machine.

use spiffa_app_core::http;
use spiffa_app_core::watch::Health;
use std::io::{Read, Write};
use std::net::{Ipv4Addr, SocketAddr, TcpStream};
use std::time::Duration;
use tauri::Url;

const CONNECT_TIMEOUT: Duration = Duration::from_secs(1);
const READ_TIMEOUT: Duration = Duration::from_secs(3);
/// The largest answer read; a longer one counts as no answer.
const MAX_ANSWER: u64 = 4 << 20;

/// What GET /api/health tells of the spiffa server at `server`.
pub fn health(server: &Url) -> Health {
    let answer = get(server, "/api/health");
    http::health(answer.as_ref().map(|(status, body)| (*status, &body[..])))
}

/// GETs `path` from `server`, a server on 127.0.0.1: the status and the body,
/// or `None` when nothing answers in time, the answer is not HTTP or it is too
/// long.
pub fn get(server: &Url, path: &str) -> Option<(u16, Vec<u8>)> {
    let port = server.port_or_known_default()?;
    let address = SocketAddr::from((Ipv4Addr::LOCALHOST, port));
    let mut stream = TcpStream::connect_timeout(&address, CONNECT_TIMEOUT).ok()?;
    stream.set_read_timeout(Some(READ_TIMEOUT)).ok()?;
    stream.write_all(&http::request(path, port)).ok()?;
    let mut raw = vec![];
    stream.take(MAX_ANSWER + 1).read_to_end(&mut raw).ok()?;
    if raw.len() as u64 > MAX_ANSWER {
        return None;
    }
    let response = http::parse(&raw)?;
    Some((response.status, response.body.to_vec()))
}
