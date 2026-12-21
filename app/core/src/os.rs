//! What differs between the systems the app runs on. Every rule takes the
//! system as a value, so each system's rules are tested on any of them.

use std::ffi::{OsStr, OsString};
use std::path::{Path, PathBuf};

/// A system the app runs on.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Os {
    Windows,
    MacOs,
    Linux,
}

impl Os {
    /// The system this app was built for.
    pub const CURRENT: Os = if cfg!(windows) {
        Os::Windows
    } else if cfg!(target_os = "macos") {
        Os::MacOs
    } else {
        Os::Linux
    };

    /// The system's name, as the bundled page's `?os=` has it.
    pub fn name(self) -> &'static str {
        match self {
            Os::Windows => "windows",
            Os::MacOs => "macos",
            Os::Linux => "linux",
        }
    }
}

/// The folders programs are installed into that the `PATH` of an app started
/// from the Finder, the Dock or a desktop lacks, by the system's custom. None
/// on Windows, whose `PATH` is the same for every program.
pub fn known_dirs(os: Os, home: Option<&Path>) -> Vec<PathBuf> {
    // not joined: these systems' paths read the same where a test runs on Windows
    let local = home.map(|home| {
        let mut dir = home.as_os_str().to_owned();
        dir.push("/.local/bin");
        PathBuf::from(dir)
    });
    let (before, after): (&[&str], &[&str]) = match os {
        Os::Windows => return vec![],
        Os::MacOs => (&["/opt/homebrew/bin", "/usr/local/bin"], &[]),
        Os::Linux => (&[], &["/usr/local/bin", "/usr/bin"]),
    };
    let before = before.iter().map(PathBuf::from);
    before
        .chain(local)
        .chain(after.iter().map(PathBuf::from))
        .collect()
}

/// The `PATH` for what the app starts: `path_var`, the app's own, after the
/// known folders it lacks, so that the server finds the programs it runs.
/// `None` where the app's own does.
pub fn child_path(os: Os, path_var: Option<&OsStr>, home: Option<&Path>) -> Option<OsString> {
    let known = known_dirs(os, home);
    if known.is_empty() {
        return None;
    }
    let listed = path_dirs(os, path_var);
    let mut path = OsString::new();
    let added = known.iter().filter(|dir| !listed.contains(dir));
    for part in added
        .map(|dir| dir.as_os_str())
        .chain(path_var.filter(|path| !path.is_empty()))
    {
        if !path.is_empty() {
            path.push(":");
        }
        path.push(part);
    }
    Some(path)
}

/// The folders of a `PATH`, without the empty and the relative entries, which
/// name a folder of wherever the app was started.
pub fn path_dirs(os: Os, path_var: Option<&OsStr>) -> Vec<PathBuf> {
    let Some(path) = path_var else {
        return vec![];
    };
    let path = path.to_string_lossy();
    path.split(if os == Os::Windows { ';' } else { ':' })
        .map(|dir| match os {
            Os::Windows => dir.trim_matches('"'),
            _ => dir,
        })
        .filter(|dir| is_absolute(os, dir))
        .map(PathBuf::from)
        .collect()
}

/// Whether `path` is absolute by `os`'s rules, whatever system this runs on.
fn is_absolute(os: Os, path: &str) -> bool {
    match os {
        Os::Windows => {
            let drive = matches!(path.as_bytes(), [letter, b':', b'\\' | b'/', ..] if letter.is_ascii_alphabetic());
            drive || path.starts_with(r"\\")
        }
        _ => path.starts_with('/'),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn paths(list: &[&str]) -> Vec<PathBuf> {
        list.iter().map(PathBuf::from).collect()
    }

    fn child(os: Os, path: Option<&str>, home: Option<&str>) -> Option<String> {
        child_path(os, path.map(OsStr::new), home.map(Path::new))
            .map(|path| path.into_string().unwrap())
    }

    #[test]
    fn names_are_the_bundled_pages() {
        assert_eq!(Os::Windows.name(), "windows");
        assert_eq!(Os::MacOs.name(), "macos");
        assert_eq!(Os::Linux.name(), "linux");
    }

    #[test]
    fn known_dirs_per_os() {
        assert_eq!(
            known_dirs(Os::MacOs, Some(Path::new("/Users/u"))),
            paths(&["/opt/homebrew/bin", "/usr/local/bin", "/Users/u/.local/bin"])
        );
        assert_eq!(
            known_dirs(Os::MacOs, None),
            paths(&["/opt/homebrew/bin", "/usr/local/bin"])
        );
        assert_eq!(
            known_dirs(Os::Linux, Some(Path::new("/home/u"))),
            paths(&["/home/u/.local/bin", "/usr/local/bin", "/usr/bin"])
        );
        assert!(known_dirs(Os::Windows, Some(Path::new("/home/u"))).is_empty());
    }

    #[test]
    fn child_path_adds_known_dirs_on_macos() {
        let cases = [
            (
                Some("/usr/bin:/bin"),
                "/opt/homebrew/bin:/usr/local/bin:/Users/u/.local/bin:/usr/bin:/bin",
            ),
            // A folder that is there already is not added again.
            (
                Some("/usr/bin:/opt/homebrew/bin:/bin"),
                "/usr/local/bin:/Users/u/.local/bin:/usr/bin:/opt/homebrew/bin:/bin",
            ),
            (
                Some("/Users/u/.local/bin:/usr/local/bin:/opt/homebrew/bin"),
                "/Users/u/.local/bin:/usr/local/bin:/opt/homebrew/bin",
            ),
            (None, "/opt/homebrew/bin:/usr/local/bin:/Users/u/.local/bin"),
            (
                Some(""),
                "/opt/homebrew/bin:/usr/local/bin:/Users/u/.local/bin",
            ),
        ];
        for (path, want) in cases {
            assert_eq!(
                child(Os::MacOs, path, Some("/Users/u")).as_deref(),
                Some(want),
                "{path:?}"
            );
        }
        assert_eq!(child(Os::Windows, Some(r"C:\a"), Some(r"C:\Users\u")), None);
    }

    #[test]
    fn path_entries_are_judged_by_the_os() {
        assert_eq!(
            path_dirs(
                Os::Windows,
                Some(OsStr::new(
                    r#"C:\a;;relative;\rooted;C:relative;"D:\with space";\\server\share\bin;e:/b"#
                ))
            ),
            paths(&[r"C:\a", r"D:\with space", r"\\server\share\bin", "e:/b"])
        );
        assert_eq!(
            path_dirs(Os::MacOs, Some(OsStr::new("/a::relative:./b:/c;d"))),
            paths(&["/a", "/c;d"])
        );
        assert!(path_dirs(Os::Linux, None).is_empty());
    }
}
