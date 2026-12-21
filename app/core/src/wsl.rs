//! The Spiffa in WSL: when the app starts WSL for it, and has the `spiffa`
//! command in it start Spiffa.

use crate::launch::Started;
use crate::watch::{Failure, Health, StartOutcome, Starter};
use url::Url;

/// What `start` asks of Windows and WSL. What goes wrong is logged there.
pub trait Wsl {
    /// What answers at `server`.
    fn health(&self, server: &Url) -> Health;
    /// Runs the `Spiffa WSL` task, which starts WSL, and returns at once.
    fn run_task(&self) -> Result<(), String>;
    /// The distribution that the task starts, when its definition tells.
    fn distro(&self) -> Option<String>;
    /// Whether `distro` runs. To ask starts nothing.
    fn runs(&self, distro: &str) -> Result<bool, String>;
    /// Has `spiffa start --app` run in `distro` for `starter`, which starts WSL
    /// when it does not run. An error when that tells nothing, as a `spiffa` from
    /// before `--app` does.
    fn start(&self, distro: &str, starter: Starter) -> Result<Started, String>;
}

/// Starts the Spiffa in WSL for `starter`. For the owner the task starts WSL,
/// where systemd starts Spiffa; in a WSL that runs already that starts nothing,
/// and only the `spiffa` command there tells which Spiffa it is and where it
/// answers. Where that command cannot be asked, it is the one at `expected`.
///
/// By itself the app never starts WSL, which the owner may have shut down, and
/// Spiffa with it: that is a Spiffa that they stopped. In a WSL that runs, the
/// command there starts one that crashed.
pub fn start(wsl: &impl Wsl, starter: Starter, expected: Url) -> Started {
    let distro = wsl.distro();
    if starter == Starter::App {
        let runs = match &distro {
            Some(distro) => wsl.runs(distro),
            None => Err("the task names no distribution".into()),
        };
        match runs {
            Ok(true) => {}
            Ok(false) => return (StartOutcome::Stopped, None),
            Err(said) if wsl.health(&expected) == Health::Down => {
                let why = "Windows did not say whether WSL runs.";
                let failure = Failure::new(why, "Press Try again to start Spiffa in it.", &said);
                return (StartOutcome::Failed(failure), None);
            }
            Err(_) => return (StartOutcome::Started, Some(expected)),
        }
    }
    let task = match starter {
        Starter::Owner if wsl.health(&expected) == Health::Down => wsl.run_task(),
        _ => Ok(()),
    };
    if let Some(Ok(started)) = distro.map(|distro| wsl.start(&distro, starter)) {
        return started;
    }
    let outcome = match task {
        Ok(()) => StartOutcome::Started,
        Err(said) => StartOutcome::Failed(Failure::new(
            "The Windows task that starts Spiffa in WSL did not run.",
            "Run `spiffa install` in a WSL terminal, which makes it again, then try again.",
            &said,
        )),
    };
    (outcome, Some(expected))
}

/// Whether `distro` is in `list`, what `wsl.exe --list --running --quiet`
/// prints: a name a line, in UTF-16.
pub fn is_running(list: &[u8], distro: &str) -> bool {
    let names = String::from_utf8_lossy(list).replace('\0', "");
    names
        .lines()
        .any(|name| name.trim().eq_ignore_ascii_case(distro))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::RefCell;

    /// A Windows whose WSL is as the fields say, and which notes what is run.
    struct Fake {
        answers: Health,
        distro: Option<&'static str>,
        runs: Result<bool, String>,
        task: Result<(), String>,
        starts: Result<Started, String>,
        ran: RefCell<Vec<String>>,
    }

    fn at(port: u16) -> Url {
        Url::parse(&format!("http://127.0.0.1:{port}/")).unwrap()
    }

    /// One that runs, with a Spiffa on a port of its own that does not.
    fn fake() -> Fake {
        Fake {
            answers: Health::Down,
            distro: Some("Ubuntu"),
            runs: Ok(true),
            task: Ok(()),
            starts: Ok((StartOutcome::Started, Some(at(7999)))),
            ran: RefCell::default(),
        }
    }

    impl Wsl for Fake {
        fn health(&self, server: &Url) -> Health {
            assert_eq!(server, &at(7531));
            self.answers
        }
        fn run_task(&self) -> Result<(), String> {
            self.ran.borrow_mut().push("task".into());
            self.task.clone()
        }
        fn distro(&self) -> Option<String> {
            self.distro.map(String::from)
        }
        fn runs(&self, distro: &str) -> Result<bool, String> {
            assert_eq!(distro, "Ubuntu");
            self.runs.clone()
        }
        fn start(&self, distro: &str, starter: Starter) -> Result<Started, String> {
            let ran = format!("spiffa in {distro} for {starter:?}");
            self.ran.borrow_mut().push(ran);
            self.starts.clone()
        }
    }

    /// What came of the start, and what ran for it.
    fn went(fake: Fake, starter: Starter) -> (Started, Vec<String>) {
        let started = start(&fake, starter, at(7531));
        (started, fake.ran.into_inner())
    }

    #[test]
    fn the_owners_start_starts_wsl_and_asks_its_spiffa() {
        for runs in [Ok(true), Ok(false), Err("no".into())] {
            let (started, ran) = went(Fake { runs, ..fake() }, Starter::Owner);
            assert_eq!(started, (StartOutcome::Started, Some(at(7999))));
            assert_eq!(ran, ["task", "spiffa in Ubuntu for Owner"]);
        }
        // One that answers where it is expected needs no task.
        for answers in [Health::Up, Health::Starting] {
            let up = Fake { answers, ..fake() };
            assert_eq!(went(up, Starter::Owner).1, ["spiffa in Ubuntu for Owner"]);
        }
    }

    #[test]
    fn the_apps_start_leaves_a_wsl_that_was_shut_down() {
        let shut = Fake {
            runs: Ok(false),
            ..fake()
        };
        let (started, ran) = went(shut, Starter::App);
        assert_eq!(started, (StartOutcome::Stopped, None));
        assert!(ran.is_empty(), "{ran:?}");
    }

    #[test]
    fn the_apps_start_starts_one_that_crashed_in_a_wsl_that_runs() {
        let (started, ran) = went(fake(), Starter::App);
        assert_eq!(started, (StartOutcome::Started, Some(at(7999))));
        assert_eq!(ran, ["spiffa in Ubuntu for App"]);
    }

    #[test]
    fn the_apps_start_leaves_a_wsl_that_it_cannot_ask_about() {
        for (distro, runs) in [(None, Ok(true)), (Some("Ubuntu"), Err("broken".into()))] {
            let unknown = || Fake {
                distro,
                runs: runs.clone(),
                ..fake()
            };
            let (started, ran) = went(unknown(), Starter::App);
            assert!(matches!(started.0, StartOutcome::Failed(_)), "{started:?}");
            assert!(ran.is_empty(), "{ran:?}");
            let answers = Fake {
                answers: Health::Up,
                ..unknown()
            };
            let (started, ran) = went(answers, Starter::App);
            assert_eq!(started, (StartOutcome::Started, Some(at(7531))));
            assert!(ran.is_empty(), "{ran:?}");
        }
    }

    #[test]
    fn a_spiffa_that_tells_nothing_is_where_it_is_expected() {
        // As one from before `start --app`.
        let older = || Fake {
            starts: Err("flag provided but not defined".into()),
            ..fake()
        };
        for starter in [Starter::Owner, Starter::App] {
            let (started, _) = went(older(), starter);
            assert_eq!(started, (StartOutcome::Started, Some(at(7531))));
        }
        let no_task = Fake {
            task: Err("disabled".into()),
            ..older()
        };
        let ((outcome, _), _) = went(no_task, Starter::Owner);
        assert!(matches!(outcome, StartOutcome::Failed(why) if why.said == "disabled"));
    }

    #[test]
    fn is_running_cases() {
        let utf16 = |text: &str| {
            text.encode_utf16()
                .flat_map(u16::to_le_bytes)
                .collect::<Vec<u8>>()
        };
        assert!(is_running(
            &utf16("Debian\r\nUbuntu-24.04\r\n"),
            "Ubuntu-24.04"
        ));
        assert!(is_running(&utf16("ubuntu\r\n"), "Ubuntu"));
        assert!(is_running(b"Ubuntu\n", "Ubuntu")); // with WSL_UTF8
        assert!(!is_running(&utf16("Ubuntu-24.04\r\n"), "Ubuntu"));
        assert!(!is_running(&utf16("No distribution runs.\r\n"), "Ubuntu"));
        assert!(!is_running(b"", "Ubuntu"));
    }
}
