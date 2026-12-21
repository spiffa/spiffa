//! The app's own page, which shows while Spiffa does not answer, and which
//! pages the app's window shows itself.

use crate::os::Os;
use crate::watch::{Input, Page};
use url::{form_urlencoded, Url};

/// Where the app's bundled page is, as Tauri serves it on each system.
pub fn bundled_origin(os: Os) -> Url {
    let origin = match os {
        Os::Windows => "http://tauri.localhost/",
        Os::MacOs | Os::Linux => "tauri://localhost/",
    };
    Url::parse(origin).expect("a valid origin")
}

/// The bundled page's address for `page`: in its query the system (`?os=`) and
/// whether the app carries the `spiffa` command (`cli=1`), by which it shows
/// what holds there alone, and as the fragment its state and what that says, so
/// that the page changes between them without loading again. `None` for a page
/// of the server.
pub fn fallback_page(os: Os, has_cli: bool, page: &Page) -> Option<Url> {
    let (state, words) = match page {
        Page::Server(_) => return None,
        Page::Starting => ("starting", vec![]),
        Page::SettingUp(doing) => ("setting-up", vec![("doing", doing.as_str())]),
        Page::NotSetUp => ("not-set-up", vec![]),
        Page::Down => ("down", vec![]),
        Page::Stopped => ("stopped", vec![]),
        Page::Failed(failure) => (
            if failure.setting_up {
                "set-up-failed"
            } else {
                "failed"
            },
            vec![
                ("why", failure.why.as_str()),
                ("do", &failure.todo),
                ("said", &failure.said),
                ("setup", if failure.offers_set_up { "1" } else { "" }),
            ],
        ),
    };
    let mut url = bundled_origin(os);
    url.set_path("index.html");
    url.query_pairs_mut().append_pair("os", os.name());
    if has_cli {
        url.query_pairs_mut().append_pair("cli", "1");
    }
    let mut said = form_urlencoded::Serializer::new(String::new());
    said.extend_pairs(words.into_iter().filter(|(_, text)| !text.is_empty()));
    let said = said.finish();
    let fragment = if said.is_empty() {
        state.to_string()
    } else {
        format!("{state}?{said}")
    };
    url.set_fragment(Some(&fragment));
    Some(url)
}

/// Whether a page belongs in the window: the pages of the spiffa server, once
/// it is known where that is, and the bundled page.
pub fn in_window(os: Os, server: Option<&Url>, url: &Url) -> bool {
    is_bundled(os, url) || is_servers(server, url)
}

/// Whether `url` is of the spiffa server: an address of its, or one that its
/// page made (`blob:`).
pub fn is_servers(server: Option<&Url>, url: &Url) -> bool {
    server.is_some_and(|server| server.origin() == url.origin())
}

/// What a button of the bundled page asks of the app, when the window is sent
/// to `start` or `setup` beside that page. Those are no pages: they are how the
/// page, which cannot call the app, asks it to start Spiffa or to set it up.
pub fn asks(os: Os, url: &Url) -> Option<Input> {
    if !is_bundled(os, url) {
        return None;
    }
    match url.path() {
        "/start" => Some(Input::Open),
        "/setup" => Some(Input::SetUp),
        _ => None,
    }
}

fn is_bundled(os: Os, url: &Url) -> bool {
    let own = bundled_origin(os);
    (url.scheme(), url.host_str(), url.port()) == (own.scheme(), own.host_str(), own.port())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::watch::Failure;

    const HTML: &str = include_str!("../../ui/index.html");

    fn url(url: &str) -> Url {
        Url::parse(url).unwrap()
    }

    fn states() -> [Page; 7] {
        let setting_up = Failure {
            setting_up: true,
            ..Failure::default()
        };
        [
            Page::Starting,
            Page::SettingUp(String::new()),
            Page::NotSetUp,
            Page::Down,
            Page::Stopped,
            Page::Failed(Failure::default()),
            Page::Failed(setting_up),
        ]
    }

    #[test]
    fn bundled_origin_per_os() {
        let cases = [
            (Os::Windows, "http://tauri.localhost/"),
            (Os::MacOs, "tauri://localhost/"),
            (Os::Linux, "tauri://localhost/"),
        ];
        for (os, want) in cases {
            assert_eq!(bundled_origin(os).as_str(), want, "{os:?}");
        }
    }

    #[test]
    fn fallback_page_per_os() {
        let failure = Failure {
            why: "the port is <held> & busy".into(),
            todo: "write `A=1`".into(),
            said: "x?y#z".into(),
            ..Failure::default()
        };
        let no_said = Failure {
            why: "no".into(),
            setting_up: true,
            ..Failure::default()
        };
        let cases = [
            (Os::Windows, false, Page::Starting, "http://tauri.localhost/index.html?os=windows#starting"),
            (Os::Windows, true, Page::NotSetUp, "http://tauri.localhost/index.html?os=windows&cli=1#not-set-up"),
            (Os::MacOs, true, Page::Down, "tauri://localhost/index.html?os=macos&cli=1#down"),
            (Os::Linux, false, Page::Stopped, "tauri://localhost/index.html?os=linux#stopped"),
            (
                Os::MacOs,
                false,
                Page::Failed(failure),
                "tauri://localhost/index.html?os=macos#failed?why=the+port+is+%3Cheld%3E+%26+busy&do=write+%60A%3D1%60&said=x%3Fy%23z",
            ),
            (Os::MacOs, true, Page::Failed(no_said), "tauri://localhost/index.html?os=macos&cli=1#set-up-failed?why=no"),
            (
                Os::Windows,
                true,
                Page::Failed(Failure {
                    why: "unsure".into(),
                    offers_set_up: true,
                    ..Failure::default()
                }),
                "http://tauri.localhost/index.html?os=windows&cli=1#failed?why=unsure&setup=1",
            ),
            (
                Os::Windows,
                true,
                Page::SettingUp("Added C:\\x: 5 %".into()),
                "http://tauri.localhost/index.html?os=windows&cli=1#setting-up?doing=Added+C%3A%5Cx%3A+5+%25",
            ),
        ];
        for (os, has_cli, page, want) in cases {
            let got = fallback_page(os, has_cli, &page).unwrap();
            assert_eq!(got.as_str(), want, "{os:?} {page:?}");
        }
        let server = Page::Server(url("http://127.0.0.1:7741/"));
        assert_eq!(fallback_page(Os::Windows, true, &server), None);
    }

    #[test]
    fn in_window_per_os() {
        let server = url("http://127.0.0.1:7741/");
        // The server's pages, on every system, and no other address.
        let everywhere = [
            ("http://127.0.0.1:7741/r/abc?from=1#2", true),
            ("http://127.0.0.1:7741/", true),
            ("http://127.0.0.1:8080/", false),
            ("http://localhost:7741/", false),
            ("https://github.com/", false),
            ("file:///etc/passwd", false),
            ("data:text/html,hi", false),
            ("tauri://evil/", false),
            ("tauri://localhost:1/", false),
            ("http://tauri.localhost:8080/", false),
            ("https://tauri.localhost/", false),
        ];
        let windows = [
            ("http://tauri.localhost/index.html", true),
            ("http://tauri.localhost/index.html?os=windows#down", true),
            ("tauri://localhost/", false),
            ("tauri://localhost/index.html", false),
        ];
        let macos = [
            ("tauri://localhost/index.html?os=macos#down", true),
            ("http://tauri.localhost/", false),
        ];
        for (os, own) in [
            (Os::Windows, &windows[..]),
            (Os::MacOs, &macos[..]),
            (Os::Linux, &macos[..]),
        ] {
            for (page, want) in everywhere.iter().chain(own) {
                let what = format!("{os:?} {page}");
                assert_eq!(in_window(os, Some(&server), &url(page)), *want, "{what}");
            }
            // Before it is known where the server is, no address is its.
            for (page, _) in everywhere {
                assert!(!in_window(os, None, &url(page)), "{os:?} {page}");
            }
            for (page, want) in own {
                assert_eq!(in_window(os, None, &url(page)), *want, "{os:?} {page}");
            }
        }
    }

    #[test]
    fn only_the_servers_files_are_downloaded() {
        let server = url("http://127.0.0.1:7741/");
        for (from, want) in [
            ("http://127.0.0.1:7741/api/blobs/ab12?name=x.glb", true),
            ("blob:http://127.0.0.1:7741/3f2a", true),
            ("blob:http://127.0.0.1:8080/3f2a", false),
            ("blob:https://example.com/3f2a", false),
            ("http://127.0.0.1:8080/x", false),
            ("https://example.com/x.zip", false),
            ("data:text/plain,hi", false),
            ("file:///etc/passwd", false),
        ] {
            assert_eq!(is_servers(Some(&server), &url(from)), want, "{from}");
            assert!(!is_servers(None, &url(from)), "{from}");
        }
    }

    /// The bundled page's `<section>` for `state`, with its opening tag. What
    /// it shows there is tested with its script (tools/app-page.test.mjs).
    fn section(state: &str) -> &'static str {
        HTML.split("<section ")
            .find(|section| section.starts_with(&format!("data-state=\"{state}\"")))
            .unwrap_or_else(|| panic!("index.html has no state {state}"))
            .split("</section>")
            .next()
            .unwrap()
    }

    #[test]
    fn fallback_html_has_every_state() {
        for page in states() {
            let url = fallback_page(Os::CURRENT, false, &page).unwrap();
            let section = section(url.fragment().unwrap());
            for word in ["why", "do", "said"] {
                let says = section.contains(&format!("data-say=\"{word}\""));
                assert_eq!(says, matches!(page, Page::Failed(_)), "{page:?} {word}");
            }
            let doing = section.contains("data-say=\"doing\"");
            assert_eq!(doing, matches!(page, Page::SettingUp(_)), "{page:?}");
        }
    }

    #[test]
    fn the_pages_buttons_ask_the_app() {
        for (state, to, want) in [
            ("stopped", "start", Input::Open),
            ("down", "start", Input::Open),
            ("failed", "start", Input::Open),
            ("failed", "setup", Input::SetUp),
            ("not-set-up", "setup", Input::SetUp),
            ("set-up-failed", "setup", Input::SetUp),
        ] {
            let action = format!("action=\"{to}\"");
            let forms = section(state).split("<form ").skip(1);
            let tags: Vec<&str> = forms.map(|form| form.split('>').next().unwrap()).collect();
            assert!(
                tags.iter().any(|tag| tag.contains(&action)),
                "{state} {tags:?}"
            );
            for os in [Os::Windows, Os::MacOs, Os::Linux] {
                let page = fallback_page(os, true, &Page::Stopped).unwrap();
                // What a browser asks for when the form is sent.
                let mut sent = page.join(to).unwrap();
                sent.set_query(Some(""));
                assert_eq!(asks(os, &sent), Some(want.clone()), "{os:?} {sent}");
                assert_eq!(asks(os, &page), None);
            }
        }
        for (os, other) in [
            (Os::Windows, "http://127.0.0.1:7741/start"),
            (Os::Windows, "http://127.0.0.1:7741/setup"),
            (Os::Windows, "tauri://localhost/setup"),
            (Os::MacOs, "http://tauri.localhost/setup"),
            (Os::MacOs, "tauri://localhost/setup/x"),
        ] {
            assert_eq!(asks(os, &url(other)), None, "{other}");
        }
    }

    #[test]
    fn fallback_links_go_to_the_homepage() {
        let config: serde_json::Value =
            serde_json::from_str(include_str!("../../src-tauri/tauri.conf.json")).unwrap();
        let homepage = config["bundle"]["homepage"].as_str().unwrap();
        let links: Vec<&str> = HTML
            .split("<a ")
            .skip(1)
            .map(|tag| tag.split_once("href=\"").unwrap().1)
            .map(|rest| rest.split('"').next().unwrap())
            .collect();
        assert_eq!(links, vec![homepage]);
    }
}
