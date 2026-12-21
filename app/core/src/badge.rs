//! The tray's badge: what waits for the owner in each project, as the tray
//! icon and its tooltip show it, and the address of the pairing card.

use crate::os::Os;

/// What the tray shows.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Badge {
    /// Spiffa is not up.
    Down,
    /// Spiffa is up, but what waits could not be read: never an old number.
    Unknown,
    /// This many threads wait for the owner, by project name.
    Waiting(Vec<(String, u32)>),
}

impl Badge {
    /// The tray's tooltip, in the ui-spec's words.
    pub fn tooltip(&self) -> String {
        match self {
            Badge::Waiting(list) => tooltip(list),
            Badge::Down => "Spiffa · not running".into(),
            Badge::Unknown => "Spiffa · can't read what's waiting".into(),
        }
    }
}

/// The icons of the counts 0–9, as `tools/tray-icons.mjs` names them.
const COUNT_ICONS: [&str; 10] = [
    "tray-0", "tray-1", "tray-2", "tray-3", "tray-4", "tray-5", "tray-6", "tray-7", "tray-8",
    "tray-9",
];

/// What waits for the owner in each project: its `name` (else its `handle`)
/// and its `awaitingOwner`, in the body of `GET /api/projects?listed=1`, or
/// `None` when it is not such a list.
pub fn waiting_by_project(body: &[u8]) -> Option<Vec<(String, u32)>> {
    let projects: Vec<serde_json::Value> = serde_json::from_slice(body).ok()?;
    projects
        .iter()
        .map(|project| {
            let name = project
                .get("name")
                .and_then(|name| name.as_str())
                .filter(|name| !name.is_empty())
                .or_else(|| project.get("handle")?.as_str())?;
            let waiting = u32::try_from(project.get("awaitingOwner")?.as_u64()?).ok()?;
            Some((name.to_string(), waiting))
        })
        .collect()
}

/// The tooltip for what waits in each project of `list`: "Spiffa: demo 2 ·
/// tools 1", leaving out the projects where nothing waits.
pub fn tooltip(list: &[(String, u32)]) -> String {
    let waits: Vec<String> = list
        .iter()
        .filter(|(_, waiting)| *waiting > 0)
        .map(|(name, waiting)| format!("{name} {waiting}"))
        .collect();
    if waits.is_empty() {
        "Spiffa: nothing waits".into()
    } else {
        format!("Spiffa: {}", waits.join(" · "))
    }
}

/// The tray icon for `badge`, a PNG of `src-tauri/icons/tray/` without `.png`:
/// with the count on it, but on macOS, whose menu bar has the count beside a
/// plain icon (`tray_title`).
pub fn tray_icon_name(os: Os, badge: &Badge) -> &'static str {
    match (os, count(badge)) {
        (Os::MacOs, Some(_)) => "tray-mac",
        (Os::MacOs, None) => "tray-mac-down",
        (_, Some(count)) => COUNT_ICONS
            .get(count as usize)
            .copied()
            .unwrap_or("tray-9plus"),
        (_, None) => "tray-down",
    }
}

/// The text beside the icon in macOS' menu bar: how much waits, 1 to 9 or
/// "9+", and none when nothing does or that is not known. Other systems have
/// it on the icon.
pub fn tray_title(os: Os, badge: &Badge) -> Option<String> {
    match (os, count(badge)) {
        (Os::MacOs, Some(count @ 1..=9)) => Some(count.to_string()),
        (Os::MacOs, Some(10..)) => Some("9+".into()),
        _ => None,
    }
}

/// The sum of what waits in every project, when it is known.
fn count(badge: &Badge) -> Option<u32> {
    match badge {
        Badge::Waiting(list) => Some(
            list.iter()
                .fold(0, |sum, (_, waiting)| sum.saturating_add(*waiting)),
        ),
        Badge::Down | Badge::Unknown => None,
    }
}

/// The page of the server with the pairing card open on a fresh link, by its
/// address below the server's.
pub const PAIR: &str = "devices?pair=1";

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn waiting_by_project_reads_names() {
        let two = br#"[{"handle":"demo","name":"Demo","awaitingOwner":2},{"handle":"tools","name":"","awaitingOwner":0},{"handle":"x","awaitingOwner":1}]"#;
        assert_eq!(
            waiting_by_project(two),
            Some(vec![
                ("Demo".to_string(), 2),
                ("tools".to_string(), 0),
                ("x".to_string(), 1)
            ])
        );
        assert_eq!(waiting_by_project(b"[]"), Some(vec![]));
        assert_eq!(waiting_by_project(br#"[{"handle":"demo"}]"#), None);
        assert_eq!(waiting_by_project(br#"[{"awaitingOwner":1}]"#), None);
        assert_eq!(waiting_by_project(br#"{"error":"x"}"#), None);
        assert_eq!(waiting_by_project(b"<html>not json</html>"), None);
    }

    #[test]
    fn tooltip_names_projects_with_waits() {
        let list = |l: &[(&str, u32)]| -> Vec<(String, u32)> {
            l.iter().map(|(name, n)| (name.to_string(), *n)).collect()
        };
        assert_eq!(
            tooltip(&list(&[("demo", 2), ("tools", 0)])),
            "Spiffa: demo 2"
        );
        assert_eq!(
            tooltip(&list(&[("demo", 2), ("tools", 0), ("site", 1)])),
            "Spiffa: demo 2 · site 1"
        );
        assert_eq!(tooltip(&list(&[("tools", 0)])), "Spiffa: nothing waits");
        assert_eq!(tooltip(&[]), "Spiffa: nothing waits");
    }

    fn waiting(list: &[(&str, u32)]) -> Badge {
        Badge::Waiting(
            list.iter()
                .map(|(name, n)| (name.to_string(), *n))
                .collect(),
        )
    }

    #[test]
    fn icon_for_the_sum() {
        assert_eq!(tray_icon_name(Os::Windows, &waiting(&[])), "tray-0");
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", 0)])),
            "tray-0"
        );
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", 1)])),
            "tray-1"
        );
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", 2), ("tools", 1)])),
            "tray-3"
        );
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", 9)])),
            "tray-9"
        );
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", 5), ("tools", 5)])),
            "tray-9plus"
        );
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", u32::MAX), ("tools", 1)])),
            "tray-9plus"
        );
        assert_eq!(tray_icon_name(Os::Windows, &Badge::Down), "tray-down");
    }

    #[test]
    fn tray_icon_name_per_os() {
        for badge in [Badge::Down, Badge::Unknown] {
            assert_eq!(tray_icon_name(Os::MacOs, &badge), "tray-mac-down");
            assert_eq!(tray_icon_name(Os::Windows, &badge), "tray-down");
        }
        assert_eq!(
            tray_icon_name(Os::MacOs, &waiting(&[("demo", 3)])),
            "tray-mac"
        );
        assert_eq!(tray_icon_name(Os::MacOs, &waiting(&[])), "tray-mac");
        assert_eq!(
            tray_icon_name(Os::Windows, &waiting(&[("demo", 3)])),
            "tray-3"
        );
    }

    #[test]
    fn tray_title_per_os() {
        let title = |os, badge: &Badge| tray_title(os, badge);
        let mac = |list: &[(&str, u32)]| title(Os::MacOs, &waiting(list));
        assert_eq!(mac(&[("a", 3), ("b", 9)]).as_deref(), Some("9+"));
        assert_eq!(mac(&[("a", 9)]).as_deref(), Some("9"));
        assert_eq!(mac(&[("a", 2)]).as_deref(), Some("2"));
        assert_eq!(mac(&[("a", 0)]), None);
        assert_eq!(title(Os::MacOs, &Badge::Down), None);
        assert_eq!(title(Os::MacOs, &Badge::Unknown), None);
        assert_eq!(title(Os::Windows, &waiting(&[("a", 2)])), None);
        assert_eq!(title(Os::Linux, &waiting(&[("a", 2)])), None);
    }

    #[test]
    fn every_tray_icon_exists() {
        let icons = concat!(env!("CARGO_MANIFEST_DIR"), "/../src-tauri/icons/tray");
        for os in [Os::Windows, Os::MacOs, Os::Linux] {
            let counts = [0, 1, 9, 10].map(|count| waiting(&[("demo", count)]));
            for badge in [Badge::Down, Badge::Unknown].iter().chain(&counts) {
                let name = tray_icon_name(os, badge);
                let path = format!("{icons}/{name}.png");
                assert!(std::path::Path::new(&path).is_file(), "{os:?}: {path}");
            }
        }
    }

    #[test]
    fn unreadable_count_is_never_a_number() {
        assert_eq!(tray_icon_name(Os::Windows, &Badge::Unknown), "tray-down");
        assert_eq!(
            Badge::Unknown.tooltip(),
            "Spiffa · can't read what's waiting"
        );
    }

    #[test]
    fn badge_tooltips() {
        assert_eq!(
            waiting(&[("demo", 2), ("tools", 0)]).tooltip(),
            "Spiffa: demo 2"
        );
        assert_eq!(waiting(&[]).tooltip(), "Spiffa: nothing waits");
        assert_eq!(Badge::Down.tooltip(), "Spiffa · not running");
    }
}
