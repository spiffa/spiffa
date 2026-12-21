//! Setting Spiffa up with the `spiffa` command that came with the app.

use crate::os::Os;
use crate::watch::Failure;
use std::path::{Path, PathBuf};

/// Where the app's own `spiffa` command is, when it came with one: in `cli`
/// beside its program, which is in `app_dir`, on Windows, where the installer
/// puts it, and beside it on macOS.
pub fn own_command(os: Os, app_dir: &Path) -> Option<PathBuf> {
    match os {
        Os::Windows => Some(app_dir.join("cli").join("spiffa.exe")),
        Os::MacOs => Some(app_dir.join("spiffa")),
        Os::Linux => None,
    }
}

/// The arguments that set Spiffa up for the app. On Windows the app starts it,
/// and no task at log on.
pub fn install_args(os: Os) -> &'static [&'static str] {
    match os {
        Os::Windows => &["install", "--app", "--no-service"],
        _ => &["install", "--app"],
    }
}

/// Whether `spiffa install`, which ended with `status`, has set Spiffa up, so
/// that the app need not again: one that failed, or was ended, is tried again.
pub fn is_set_up(status: Option<i32>) -> bool {
    status == Some(0)
}

/// Why Spiffa is not set up: `said` is the command's last line, or why it did
/// not run, and what it did is in the file `log`.
pub fn failed(said: &str, log: &Path) -> Failure {
    let todo = format!("Try again. What it did is in the file `{}`.", log.display());
    Failure {
        setting_up: true,
        ..Failure::new(
            "The app's spiffa command could not set Spiffa up.",
            &todo,
            said,
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn own_command_per_os() {
        let app = Path::new("/apps/spiffa");
        let cases = [
            (Os::Windows, Some(app.join("cli").join("spiffa.exe"))),
            (Os::MacOs, Some(app.join("spiffa"))),
            (Os::Linux, None),
        ];
        for (os, want) in cases {
            assert_eq!(own_command(os, app), want, "{os:?}");
        }
    }

    #[test]
    fn the_app_starts_spiffa_on_windows() {
        assert!(install_args(Os::Windows).contains(&"--no-service"));
        assert!(!install_args(Os::MacOs).contains(&"--no-service"));
        for os in [Os::Windows, Os::MacOs] {
            assert_eq!(install_args(os)[..2], ["install", "--app"]);
        }
    }

    #[test]
    fn only_an_install_that_worked_is_done() {
        assert!(is_set_up(Some(0)));
        for status in [Some(1), Some(130), None] {
            assert!(!is_set_up(status), "{status:?}");
        }
    }

    #[test]
    fn a_failure_names_the_log() {
        let failure = failed("spiffa: no", Path::new("/x/installer.log"));
        assert!(failure.setting_up);
        assert_eq!(failure.said, "spiffa: no");
        assert!(failure.todo.contains("`/x/installer.log`"));
    }
}
