//! The `spiffa` command that the macOS app carries: when the app sets it up,
//! and where its link on the `PATH` may go.

use std::path::{Path, PathBuf};

/// Where the app links its command: every shell's `PATH` on macOS has the
/// folder.
pub const PATH_LINK: &str = "/usr/local/bin/spiffa";

/// What `PATH_LINK` is now.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Existing {
    Missing,
    LinkTo(PathBuf),
    /// A file or a folder.
    Other,
}

/// What the app does about it.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LinkPlan {
    Create,
    Keep,
    Replace,
    LeaveAlone,
}

/// Whether `command` is the one that a Spiffa app carries, this or another
/// copy of it.
pub fn is_an_apps(command: &Path) -> bool {
    command.ends_with("Spiffa.app/Contents/MacOS/spiffa")
}

/// What to do about `PATH_LINK` for `own`, the command that this app carries:
/// nothing that the app did not make is replaced.
pub fn link_plan(existing: &Existing, own: &Path) -> LinkPlan {
    match existing {
        Existing::Missing => LinkPlan::Create,
        Existing::LinkTo(to) if to == own => LinkPlan::Keep,
        // the app was moved, or an older copy of it made the link
        Existing::LinkTo(to) if is_an_apps(to) => LinkPlan::Replace,
        Existing::LinkTo(_) | Existing::Other => LinkPlan::LeaveAlone,
    }
}

/// Whether this start is the first one of the app's `version`, by `marker`,
/// what an earlier start noted.
pub fn first_start_due(marker: Option<&str>, version: &str) -> bool {
    marker.map(str::trim) != Some(version)
}

/// osascript's arguments to make the link as an administrator, which macOS
/// asks the user for once. `own` is an argument of the script, never a part of
/// it.
pub fn link_as_administrator(own: &Path) -> Vec<String> {
    let link = format!(
        "do shell script \"/bin/mkdir -p /usr/local/bin && /bin/ln -sfn \" & quoted form of (item 1 of argv) & \" {PATH_LINK}\" with prompt \"Spiffa wants to add the spiffa command to /usr/local/bin.\" with administrator privileges"
    );
    let own = own.to_string_lossy();
    ["-e", "on run argv", "-e", &link, "-e", "end run", &own]
        .map(String::from)
        .to_vec()
}

#[cfg(test)]
mod tests {
    use super::*;

    const OWN: &str = "/Applications/Spiffa.app/Contents/MacOS/spiffa";

    #[test]
    fn link_plan_table() {
        let to = |path: &str| Existing::LinkTo(path.into());
        for (existing, want) in [
            (Existing::Missing, LinkPlan::Create),
            (to(OWN), LinkPlan::Keep),
            (
                to("/Users/u/Downloads/Spiffa.app/Contents/MacOS/spiffa"),
                LinkPlan::Replace,
            ),
            (to("/opt/homebrew/bin/spiffa"), LinkPlan::LeaveAlone),
            (
                to("/Users/u/src/spiffa/dist/spiffa-darwin-arm64"),
                LinkPlan::LeaveAlone,
            ),
            (
                to("/Users/u/NotSpiffa.app/Contents/MacOS/spiffa"),
                LinkPlan::LeaveAlone,
            ),
            (Existing::Other, LinkPlan::LeaveAlone),
        ] {
            assert_eq!(link_plan(&existing, Path::new(OWN)), want, "{existing:?}");
        }
    }

    #[test]
    fn first_start_due_cases() {
        assert!(first_start_due(None, "0.3.0"));
        assert!(!first_start_due(Some("0.3.0"), "0.3.0"));
        assert!(!first_start_due(Some("0.3.0\n"), "0.3.0"));
        assert!(first_start_due(Some("0.2.9"), "0.3.0"));
        assert!(first_start_due(Some(""), "0.3.0"));
    }

    #[test]
    fn the_command_is_no_part_of_the_administrators_script() {
        let own = "/Users/u/a \"b\" $(c)/Spiffa.app/Contents/MacOS/spiffa";
        let args = link_as_administrator(Path::new(own));
        assert_eq!(args.last().unwrap(), own);
        assert_eq!(args.iter().filter(|arg| arg.contains("$(c)")).count(), 1);
        assert!(args[3].contains("quoted form of (item 1 of argv)"));
        assert!(args[3].contains(" /usr/local/bin/spiffa\" with prompt"));
    }
}
