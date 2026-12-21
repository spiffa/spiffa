//! Which `spiffa://` links the app opens, and where.

use url::Url;

/// The longest slug a link may name.
const MAX_SLUG: usize = 120;

/// The longest project handle a link may name.
const MAX_HANDLE: usize = 40;

/// The page of the server that `link` opens, by its address below the server's:
/// `spiffa://p/<handle>/a/<slug>[/v/<n>][#t-<hex>]` →
/// `p/<handle>/a/<slug>[/v/<n>][#t-<hex>]`, the page of an asset of a
/// project (`-` for no project), and the old
/// `spiffa://a/<slug>[/v/<n>][#t-<hex>]` → `a/<slug>[/v/<n>][#t-<hex>]`.
/// A handle is at most 40 characters, runs of lowercase letters and digits
/// joined by single `-`, or `-` alone. Each slug segment is a lowercase letter
/// or digit followed by those, `.`, `_` or `-`; the slug is at most 120
/// characters; a version is digits; a thread is 4 to 32 lowercase hex digits.
/// Anything else, such as a query, a user, a port or another host, is `None`:
/// the link only opens the window.
pub fn app_link(link: &Url) -> Option<String> {
    let plain = link.scheme() == "spiffa"
        && matches!(link.host_str(), Some("a" | "p"))
        && link.username().is_empty()
        && link.password().is_none()
        && link.port().is_none()
        && link.query().is_none();
    if !plain || !link.fragment().is_none_or(is_thread) {
        return None;
    }
    // The parser has already removed `.` and `..` segments.
    let path = link.path().strip_prefix('/')?;
    let (prefix, rest) = if link.host_str() == Some("p") {
        let (handle, rest) = path.split_once('/')?;
        if !is_handle(handle) {
            return None;
        }
        (format!("p/{handle}/a/"), rest.strip_prefix("a/")?)
    } else {
        ("a/".to_string(), path)
    };
    let (slug, version) = match rest.split_once("/v/") {
        Some((slug, version)) => (slug, Some(version)),
        None => (rest, None),
    };
    if slug.len() > MAX_SLUG
        || !slug.split('/').all(is_slug_segment)
        || !version.is_none_or(is_digits)
    {
        return None;
    }
    let thread = link.fragment().map(|thread| format!("#{thread}"));
    Some(format!("{prefix}{rest}{}", thread.unwrap_or_default()))
}

fn is_slug_segment(segment: &str) -> bool {
    let mut chars = segment.chars();
    chars
        .next()
        .is_some_and(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
        && chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || "._-".contains(c))
}

fn is_handle(handle: &str) -> bool {
    handle == "-"
        || handle.len() <= MAX_HANDLE
            && handle.split('-').all(|run| {
                !run.is_empty()
                    && run
                        .chars()
                        .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
            })
}

fn is_digits(text: &str) -> bool {
    !text.is_empty() && text.chars().all(|c| c.is_ascii_digit())
}

fn is_thread(fragment: &str) -> bool {
    fragment.strip_prefix("t-").is_some_and(|hex| {
        (4..=32).contains(&hex.len())
            && hex
                .chars()
                .all(|c| c.is_ascii_digit() || ('a'..='f').contains(&c))
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn base() -> Url {
        Url::parse("http://127.0.0.1:7531/").unwrap()
    }

    fn opened(link: &str) -> Option<String> {
        let page = app_link(&Url::parse(link).unwrap())?;
        Some(base().join(&page).unwrap().into())
    }

    #[test]
    fn asset_and_thread_links_open_under_a() {
        let longest = "a".repeat(120);
        let cases = [
            ("spiffa://a/char-06", "http://127.0.0.1:7531/a/char-06"),
            (
                "spiffa://a/char-06/v/3#t-1a2b3c4d",
                "http://127.0.0.1:7531/a/char-06/v/3#t-1a2b3c4d",
            ),
            (
                "spiffa://a/game/chars/char-06.hat/v/12",
                "http://127.0.0.1:7531/a/game/chars/char-06.hat/v/12",
            ),
            ("spiffa://a/x/../hero", "http://127.0.0.1:7531/a/hero"),
            (
                &format!("spiffa://a/{longest}"),
                &format!("http://127.0.0.1:7531/a/{longest}"),
            ),
        ];
        for (link, want) in cases {
            assert_eq!(opened(link).as_deref(), Some(want), "{link}");
        }
    }

    #[test]
    fn project_asset_links_open_under_p() {
        let handle40 = "h".repeat(40);
        let cases = [
            (
                "spiffa://p/repo/a/repo/feat",
                "http://127.0.0.1:7531/p/repo/a/repo/feat",
            ),
            (
                "spiffa://p/my-game/a/char-06/v/3#t-1a2b3c4d",
                "http://127.0.0.1:7531/p/my-game/a/char-06/v/3#t-1a2b3c4d",
            ),
            (
                "spiffa://p/-/a/hero/v/2",
                "http://127.0.0.1:7531/p/-/a/hero/v/2",
            ),
            (
                &format!("spiffa://p/{handle40}/a/x"),
                &format!("http://127.0.0.1:7531/p/{handle40}/a/x"),
            ),
        ];
        for (link, want) in cases {
            assert_eq!(opened(link).as_deref(), Some(want), "{link}");
        }
    }

    #[test]
    fn anything_else_only_shows_the_window() {
        let too_long = format!("spiffa://a/{}", "a".repeat(121));
        let cases = [
            "spiffa://a/",
            "spiffa://a//x",
            "spiffa://a/.x",
            "spiffa://a/-x",
            "spiffa://a/Hero",
            "spiffa://a/hero%2Fx",
            "spiffa://a/hero?x=1",
            "spiffa://a/hero?",
            "spiffa://a/hero#other",
            "spiffa://a/hero#t-xyz1",
            "spiffa://a/hero#t-12",
            "spiffa://a/hero#",
            "spiffa://a/hero/v/3x",
            "spiffa://a/hero/v/",
            "spiffa://u@a/hero",
            "spiffa://a:80/hero",
            "spiffa://r/abc123",
            "spiffa://evil.example/hero",
            "https://a/hero",
            &too_long,
            "spiffa://p/repo",
            "spiffa://p/repo/",
            "spiffa://p/repo/a/",
            "spiffa://p/repo/assets",
            "spiffa://p/Repo/a/hero",
            "spiffa://p/-repo/a/hero",
            "spiffa://p/repo-/a/hero",
            "spiffa://p/re--po/a/hero",
            "spiffa://p/--/a/hero",
            "spiffa://p//a/hero",
            "spiffa://p/re.po/a/hero",
            "spiffa://p/repo/a/hero?x=1",
            "spiffa://p/repo/a/Hero",
            &format!("spiffa://p/{}/a/x", "h".repeat(41)),
        ];
        for link in cases {
            assert_eq!(opened(link), None, "{link}");
        }
    }
}
