//! How the app starts Spiffa: through the Windows task that starts WSL, by
//! the `spiffa` command, or not at all, as Spiffa is not set up.

use crate::os::{child_path, known_dirs, path_dirs, Os};
use crate::setup::own_command;
use crate::watch::{Failure, StartOutcome, Starter};
use std::ffi::OsStr;
use std::fmt;
use std::io;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use url::Url;

/// The Windows task that `spiffa install` makes in WSL, which starts WSL and
/// so its Spiffa (`taskName` in internal/install).
pub const WSL_TASK: &str = "Spiffa WSL";

/// How a start went, and where the app's Spiffa answers, when that is known.
pub type Started = (StartOutcome, Option<Url>);

/// The one way to start Spiffa that `SPIFFA_APP_START` forces.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Prefer {
    Wsl,
    Native,
}

/// The value of `SPIFFA_APP_START`: `wsl` or `native`, in any case; any
/// other forces nothing.
pub fn prefer(value: Option<&str>) -> Option<Prefer> {
    match value?.to_ascii_lowercase().as_str() {
        "wsl" => Some(Prefer::Wsl),
        "native" => Some(Prefer::Native),
        _ => None,
    }
}

/// What starts Spiffa here.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Launcher {
    /// The `Spiffa WSL` task.
    WslTask,
    /// This `spiffa` command, by its `start`.
    Cli(PathBuf),
    /// Neither is there.
    NotSetUp,
    /// Windows does not say whether it has the task: the `spiffa` command,
    /// when there is one, whose "not set up" is no answer then (`unsure`).
    Unsure(Option<PathBuf>),
}

impl fmt::Display for Launcher {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Launcher::WslTask => write!(f, "wsl task"),
            Launcher::Cli(path) => write!(f, "native {}", path.display()),
            Launcher::NotSetUp => write!(f, "not set up"),
            Launcher::Unsure(cli) => {
                let cli = cli
                    .as_ref()
                    .map_or("none".into(), |cli| cli.display().to_string());
                write!(
                    f,
                    "native {cli}, as Windows does not say whether the wsl task is there"
                )
            }
        }
    }
}

/// What starts Spiffa: on Windows the `Spiffa WSL` task when there is one
/// (`wsl_task`, `None` where Windows does not say), as that Spiffa has the
/// owner's reviews then; else the `spiffa` command `cli`; else nothing.
/// `prefer` leaves only its own way.
pub fn pick(
    os: Os,
    prefer: Option<Prefer>,
    wsl_task: Option<bool>,
    cli: Option<PathBuf>,
) -> Launcher {
    if os == Os::Windows && prefer != Some(Prefer::Native) {
        match wsl_task {
            Some(true) => return Launcher::WslTask,
            None if prefer == Some(Prefer::Wsl) => return Launcher::WslTask,
            None => return Launcher::Unsure(cli),
            Some(false) => {}
        }
    }
    match cli {
        Some(cli) if prefer != Some(Prefer::Wsl) => Launcher::Cli(cli),
        _ => Launcher::NotSetUp,
    }
}

/// Whether Windows has the task, by its list of tasks, `listed` in it and
/// whether that is all of them (`whole`), else, as Windows gives no list when a
/// task of another program's is broken, by its name (`by_name`): `None` where
/// neither tells.
pub fn task_there(listed: bool, whole: bool, by_name: impl FnOnce() -> bool) -> Option<bool> {
    if listed || whole {
        return Some(listed);
    }
    by_name().then_some(true)
}

/// How a start went that Windows left unsure of (`Launcher::Unsure`): a Spiffa
/// that is not set up on Windows itself may be one in WSL, so the owner is told
/// that, and offered to set Spiffa up on Windows as well where the app carries
/// the command (`has_own`). `said` is what Windows said.
pub fn unsure(outcome: StartOutcome, said: &str, has_own: bool) -> StartOutcome {
    if outcome != StartOutcome::NotSetUp {
        return outcome;
    }
    StartOutcome::Failed(Failure {
        offers_set_up: has_own,
        ..Failure::new(
            "Windows does not say whether Spiffa runs in WSL here.",
            "Try again in a moment. If WSL has no Spiffa, set one up on Windows instead.",
            said,
        )
    })
}

/// Where the `spiffa` command may be, the first that is there being the one:
/// the folders of the app's `PATH`, the system's known folders, and last the
/// one that came with the app, whose program is in `app_dir` (`own_command`).
pub fn cli_candidates(
    os: Os,
    path_var: Option<&OsStr>,
    app_dir: &Path,
    home: Option<&Path>,
) -> Vec<PathBuf> {
    let name = match os {
        Os::Windows => "spiffa.exe",
        _ => "spiffa",
    };
    let mut candidates = vec![];
    for candidate in path_dirs(os, path_var)
        .into_iter()
        .chain(known_dirs(os, home))
        .map(|dir| dir.join(name))
        .chain(own_command(os, app_dir))
    {
        if !candidates.contains(&candidate) {
            candidates.push(candidate);
        }
    }
    candidates
}

/// The arguments of the `spiffa` command that starts Spiffa for `starter`. Which
/// Spiffa that is, and where it answers, `spiffa start --app` tells (`answer`).
pub fn start_args(starter: Starter) -> &'static [&'static str] {
    match starter {
        Starter::Owner => &["start", "--app"],
        Starter::App => &["start", "--app", "--unless-stopped"],
    }
}

/// The command that starts Spiffa for `starter` by `cli`, with the `PATH` of
/// `child_path`.
pub fn start_command(
    os: Os,
    cli: &Path,
    starter: Starter,
    path_var: Option<&OsStr>,
    home: Option<&Path>,
) -> Command {
    let mut command = Command::new(cli);
    command.args(start_args(starter)).stdin(Stdio::null());
    if let Some(path) = child_path(os, path_var, home) {
        command.env("PATH", path);
    }
    command
}

/// What the first of `commands` that can be run at all answers `run` with, or
/// why the last one could not be. One that is there and cannot be run, as a
/// file of that name that is no program, does not stand before the next.
pub fn first_to_run<T>(
    commands: Vec<PathBuf>,
    mut run: impl FnMut(&Path) -> io::Result<T>,
) -> Option<(PathBuf, io::Result<T>)> {
    let mut last = None;
    for command in commands {
        let ran = run(&command);
        let runs = ran.is_ok();
        last = Some((command, ran));
        if runs {
            break;
        }
    }
    last
}

/// Whether `name` is that of a `spiffa.exe` in the app's `cli` folder which the
/// installer renamed, as it was in use (`SpiffaAside` in windows/hooks.nsh).
pub fn is_old_command(name: &str) -> bool {
    name.starts_with("spiffa-") && name.ends_with(".old")
}

/// What `spiffa start --app` told, in what it printed: how its start went, and
/// where the app's Spiffa answers, when it knows. `None` when that is no answer
/// of its. An address is taken only on this machine's loopback.
pub fn answer(said: &str) -> Option<Started> {
    let answer: serde_json::Value = serde_json::from_str(said.lines().last()?).ok()?;
    let text = |key: &str| answer.get(key).and_then(|value| value.as_str());
    let server = text("url")
        .and_then(|url| Url::parse(url).ok())
        .filter(|url| url.scheme() == "http" && url.host_str() == Some("127.0.0.1"));
    let outcome = match text("state")? {
        "running" | "starting" => {
            server.as_ref()?;
            StartOutcome::Started
        }
        "stopped" => StartOutcome::Stopped,
        "not-set-up" => StartOutcome::NotSetUp,
        "failed" => StartOutcome::Failed(failure(
            text("why")?,
            text("do"),
            text("said").unwrap_or_default(),
        )),
        _ => return None,
    };
    Some((outcome, server))
}

/// Why Spiffa does not start, in the words of its command. One that came before
/// `do` and `said` has the error itself for a reason.
fn failure(why: &str, todo: Option<&str>, said: &str) -> Failure {
    match todo {
        Some(todo) => Failure::new(why, todo, said),
        None => Failure::new("Spiffa could not be started.", DOCTOR, why),
    }
}

/// What to do where the app knows no better.
pub const DOCTOR: &str = "In a terminal, run `spiffa doctor`: it says what to do.";

/// The port that Spiffa answers on unless it is told another
/// (`config.DefaultPort`).
pub const DEFAULT_PORT: u16 = 7531;

/// Where a Spiffa is expected that no `spiffa` command tells of, as the one in
/// WSL when its command cannot be asked: on the port that `port`, the app's
/// `SPIFFA_PORT`, names, else the default.
pub fn expected_address(port: Option<&str>) -> Url {
    let port = port
        .and_then(|port| port.parse().ok())
        .unwrap_or(DEFAULT_PORT);
    Url::parse(&format!("http://127.0.0.1:{port}/")).expect("a valid server address")
}

/// The WSL distribution that the `Spiffa WSL` task starts, in `xml`, its
/// definition: it runs `wsl.exe -d <distribution> --exec …`.
pub fn task_distro(xml: &str) -> Option<&str> {
    let (_, rest) = xml.split_once("wsl.exe -d ")?;
    let (distro, _) = rest.split_once(" --exec ")?;
    let named = |c: char| c.is_ascii_alphanumeric() || "._-".contains(c);
    (!distro.is_empty() && distro.chars().all(named)).then_some(distro)
}

/// wsl.exe's arguments to start the Spiffa in `distro` for `starter`. The
/// shell is no log-in one, so that no variable of the user's says which Spiffa
/// it is, and `spiffa install` links the command into `~/.local/bin`.
pub fn wsl_start_args(distro: &str, starter: Starter) -> Vec<String> {
    let start = start_args(starter).join(" ");
    let script = format!("PATH=$HOME/.local/bin:$PATH; exec spiffa {start}");
    ["-d", distro, "--exec", "/bin/sh", "-c", &script]
        .map(String::from)
        .to_vec()
}

/// Whether the task `name` is in `csv`, Windows' list of its tasks
/// (`schtasks /Query /FO CSV /NH`): a line's first field is the task's path,
/// `\<name>` in the top folder. The names are the same in any language, which
/// Windows' messages are not.
pub fn task_listed(csv: &str, name: &str) -> bool {
    let path = format!("\\{name}").to_lowercase();
    csv.lines().any(|line| {
        line.strip_prefix('"')
            .and_then(|rest| rest.split_once('"'))
            .is_some_and(|(task, _)| task.to_lowercase() == path)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pick_table() {
        let cli = || Some(PathBuf::from("/x/spiffa"));
        let native = || Launcher::Cli(PathBuf::from("/x/spiffa"));
        let (yes, no, unknown) = (Some(true), Some(false), None);
        let cases = [
            (Os::Windows, None, yes, cli(), Launcher::WslTask),
            (Os::Windows, None, yes, None, Launcher::WslTask),
            (Os::Windows, None, no, cli(), native()),
            (Os::Windows, None, no, None, Launcher::NotSetUp),
            // Windows did not say: the command is asked, and its "not set up"
            // is not taken for none (unsure)
            (Os::Windows, None, unknown, cli(), Launcher::Unsure(cli())),
            (Os::Windows, None, unknown, None, Launcher::Unsure(None)),
            (Os::Windows, Some(Prefer::Native), yes, cli(), native()),
            (Os::Windows, Some(Prefer::Native), unknown, cli(), native()),
            (
                Os::Windows,
                Some(Prefer::Native),
                yes,
                None,
                Launcher::NotSetUp,
            ),
            (
                Os::Windows,
                Some(Prefer::Wsl),
                yes,
                cli(),
                Launcher::WslTask,
            ),
            (
                Os::Windows,
                Some(Prefer::Wsl),
                unknown,
                cli(),
                Launcher::WslTask,
            ),
            (
                Os::Windows,
                Some(Prefer::Wsl),
                no,
                cli(),
                Launcher::NotSetUp,
            ),
            // Only Windows has the task.
            (Os::MacOs, None, yes, cli(), native()),
            (Os::MacOs, None, unknown, cli(), native()),
            (Os::MacOs, None, no, None, Launcher::NotSetUp),
            (Os::MacOs, Some(Prefer::Wsl), yes, cli(), Launcher::NotSetUp),
            (Os::MacOs, Some(Prefer::Wsl), no, cli(), Launcher::NotSetUp),
            (Os::Linux, None, no, cli(), native()),
        ];
        for (os, prefer, wsl_task, cli, want) in cases {
            let what = format!("{os:?}, {prefer:?}, task {wsl_task:?}, cli {cli:?}");
            assert_eq!(pick(os, prefer, wsl_task, cli), want, "{what}");
        }
    }

    #[test]
    fn whether_windows_has_the_task() {
        let asked = std::cell::Cell::new(false);
        let by_name = |there| {
            asked.set(true);
            there
        };
        // The list says it, whether or not Windows gave all of it.
        assert_eq!(task_there(true, true, || by_name(false)), Some(true));
        assert_eq!(task_there(true, false, || by_name(false)), Some(true));
        assert_eq!(task_there(false, true, || by_name(true)), Some(false));
        assert!(!asked.get(), "asked by name with a list");
        // With no list, its name tells that it is there, not that it is not.
        assert_eq!(task_there(false, false, || by_name(true)), Some(true));
        assert_eq!(task_there(false, false, || by_name(false)), None);
    }

    #[test]
    fn an_unsure_start_takes_no_answer_for_none() {
        let unsure = |outcome, has_own| unsure(outcome, "no list", has_own);
        let failed = |has_own| match unsure(StartOutcome::NotSetUp, has_own) {
            StartOutcome::Failed(failure) => failure,
            other => panic!("{other:?}"),
        };
        assert_eq!(failed(true).said, "no list");
        assert!(failed(true).why.contains("WSL"));
        assert!(failed(true).offers_set_up);
        assert!(!failed(false).offers_set_up);
        assert!(!failed(true).setting_up);
        // A Spiffa that the command has, it has.
        for outcome in [StartOutcome::Started, StartOutcome::Stopped] {
            assert_eq!(unsure(outcome.clone(), true), outcome);
        }
    }

    #[test]
    fn prefer_values() {
        assert_eq!(prefer(Some("wsl")), Some(Prefer::Wsl));
        assert_eq!(prefer(Some("WSL")), Some(Prefer::Wsl));
        assert_eq!(prefer(Some("native")), Some(Prefer::Native));
        assert_eq!(prefer(Some("")), None);
        assert_eq!(prefer(Some("other")), None);
        assert_eq!(prefer(None), None);
    }

    #[test]
    fn cli_candidates_windows() {
        // Joined as the code joins them, so the test holds on any system.
        let join = |dir: &str, rest: &[&str]| {
            rest.iter()
                .fold(PathBuf::from(dir), |path, part| path.join(part))
        };
        assert_eq!(
            cli_candidates(
                Os::Windows,
                Some(OsStr::new(r"C:\a;;relative;C:\b")),
                Path::new(r"C:\Apps\Spiffa"),
                Some(Path::new(r"C:\Users\u"))
            ),
            vec![
                join(r"C:\a", &["spiffa.exe"]),
                join(r"C:\b", &["spiffa.exe"]),
                join(r"C:\Apps\Spiffa", &["cli", "spiffa.exe"]),
            ]
        );
    }

    #[test]
    fn cli_candidates_macos() {
        let want: Vec<PathBuf> = [
            "/usr/bin/spiffa",
            "/opt/homebrew/bin/spiffa",
            "/usr/local/bin/spiffa",
            "/Users/u/.local/bin/spiffa",
            "/Applications/Spiffa.app/Contents/MacOS/spiffa",
        ]
        .iter()
        .map(PathBuf::from)
        .collect();
        assert_eq!(
            cli_candidates(
                Os::MacOs,
                Some(OsStr::new("/usr/bin:/opt/homebrew/bin")),
                Path::new("/Applications/Spiffa.app/Contents/MacOS"),
                Some(Path::new("/Users/u"))
            ),
            want
        );
    }

    #[test]
    fn cli_candidates_linux() {
        let want: Vec<PathBuf> = [
            "/home/u/.local/bin/spiffa",
            "/usr/local/bin/spiffa",
            "/usr/bin/spiffa",
        ]
        .iter()
        .map(PathBuf::from)
        .collect();
        assert_eq!(
            cli_candidates(
                Os::Linux,
                None,
                Path::new("/opt/spiffa"),
                Some(Path::new("/home/u"))
            ),
            want
        );
    }

    #[test]
    fn task_listed_cases() {
        let listed = |csv: &str| task_listed(csv, WSL_TASK);
        assert!(listed("\"\\Spiffa WSL\",\"N/A\",\"Ready\"\r\n"));
        assert!(listed("\"\\spiffa wsl\",\"N/A\",\"Ready\"\r\n"));
        // The names are the same in any language of Windows.
        assert!(listed(concat!(
            "\"\\Microsoft\\Windows\\Defrag\\ScheduledDefrag\",\"Nicht zutreffend\",\"Bereit\"\r\n",
            "\"\\Spiffa WSL\",\"Nicht zutreffend\",\"Bereit\"\r\n",
            "\"\\Zeit\",\"Nicht zutreffend\",\"Bereit\"\r\n",
        )));
        assert!(!listed("\"\\Folder\\Spiffa WSL\",\"N/A\",\"Ready\"\r\n"));
        assert!(!listed("\"\\Spiffa WSL 2\",\"N/A\",\"Ready\"\r\n"));
        assert!(!listed("\"\\Spiffa\",\"N/A\",\"Ready\"\r\n"));
        assert!(!listed("\"\\Other\",\"\\Spiffa WSL\",\"Ready\"\r\n"));
        assert!(!listed("INFO: Spiffa WSL\r\n"));
        assert!(!listed(""));
    }

    #[test]
    fn start_command_runs_the_start_with_the_childs_path() {
        let command = |os, starter| {
            start_command(
                os,
                Path::new("/x/spiffa"),
                starter,
                Some(OsStr::new("/usr/bin")),
                Some(Path::new("/Users/u")),
            )
        };
        let owners = command(Os::MacOs, Starter::Owner);
        assert_eq!(owners.get_program(), "/x/spiffa");
        assert_eq!(owners.get_args().collect::<Vec<_>>(), ["start", "--app"]);
        let path = OsStr::new("/opt/homebrew/bin:/usr/local/bin:/Users/u/.local/bin:/usr/bin");
        assert_eq!(
            owners.get_envs().collect::<Vec<_>>(),
            [(OsStr::new("PATH"), Some(path))]
        );
        let apps = command(Os::Windows, Starter::App);
        assert_eq!(
            apps.get_args().collect::<Vec<_>>(),
            ["start", "--app", "--unless-stopped"]
        );
        assert_eq!(apps.get_envs().count(), 0);
    }

    #[test]
    fn a_command_that_cannot_run_does_not_stand_before_the_next() {
        let ran = |names: &[&str]| {
            let commands = names.iter().map(PathBuf::from).collect();
            let first = first_to_run(commands, |command| {
                let name = command.to_str().unwrap();
                if name.starts_with("bad") {
                    return Err(io::Error::from(io::ErrorKind::PermissionDenied));
                }
                Ok(format!("{name} ran"))
            });
            first.map(|(command, ran)| (command.to_str().unwrap().to_string(), ran.ok()))
        };
        let good = Some(("good".to_string(), Some("good ran".to_string())));
        assert_eq!(ran(&["good", "other"]), good);
        assert_eq!(ran(&["bad", "good", "other"]), good);
        assert_eq!(ran(&["bad", "bad2"]), Some(("bad2".to_string(), None)));
        assert_eq!(ran(&[]), None);
    }

    #[test]
    fn answer_cases() {
        let url = Url::parse("http://127.0.0.1:7999/").unwrap();
        let at = |state: &str| {
            format!(
                "{{\"state\":\"{state}\",\"url\":\"http://127.0.0.1:7999/\",\"home\":\"/h\"}}\n"
            )
        };
        for (said, want) in [
            (
                at("running"),
                Some((StartOutcome::Started, Some(url.clone()))),
            ),
            (
                at("starting"),
                Some((StartOutcome::Started, Some(url.clone()))),
            ),
            (
                at("stopped"),
                Some((StartOutcome::Stopped, Some(url.clone()))),
            ),
            (
                "{\"state\":\"not-set-up\",\"home\":\"/h\"}\n".into(),
                Some((StartOutcome::NotSetUp, None)),
            ),
            (
                "{\"state\":\"failed\",\"why\":\"W.\",\"do\":\"D.\",\"said\":\"s\"}".into(),
                Some((StartOutcome::Failed(Failure::new("W.", "D.", "s")), None)),
            ),
            // As 0.3.0's first builds said it.
            (
                "{\"state\":\"failed\",\"why\":\"no port\"}".into(),
                Some((
                    StartOutcome::Failed(Failure::new(
                        "Spiffa could not be started.",
                        DOCTOR,
                        "no port",
                    )),
                    None,
                )),
            ),
            // What another spiffa prints, or none.
            (at("sleeping"), None),
            (
                "running on http://127.0.0.1:7531 (version 0.2.4)\n".into(),
                None,
            ),
            ("".into(), None),
            ("{\"state\":\"running\"}".into(), None),
            // Never a server elsewhere.
            (
                "{\"state\":\"running\",\"url\":\"http://192.0.2.1:7531/\"}".into(),
                None,
            ),
            (
                "{\"state\":\"running\",\"url\":\"https://127.0.0.1:7531/\"}".into(),
                None,
            ),
        ] {
            assert_eq!(answer(&said), want, "{said}");
        }
    }

    #[test]
    fn expected_address_is_the_default_port_or_the_apps() {
        let at = |port| expected_address(port).to_string();
        assert_eq!(at(None), "http://127.0.0.1:7531/");
        assert_eq!(at(Some("7999")), "http://127.0.0.1:7999/");
        assert_eq!(at(Some("x")), "http://127.0.0.1:7531/");
    }

    #[test]
    fn task_distro_cases() {
        // As Windows prints the task that spiffa install makes.
        let xml = |program: &str, arguments: &str| {
            format!("<Exec>\r\n      <Command>{program}</Command>\r\n      <Arguments>{arguments}</Arguments>\r\n    </Exec>")
        };
        for (xml, want) in [
            (
                xml(
                    "conhost.exe",
                    "--headless wsl.exe -d Ubuntu-24.04 --exec /bin/true",
                ),
                Some("Ubuntu-24.04"),
            ),
            (
                xml(
                    "powershell.exe",
                    "-WindowStyle Hidden -Command wsl.exe -d Debian --exec /bin/true",
                ),
                Some("Debian"),
            ),
            (xml("notepad.exe", "x"), None),
            (
                xml("conhost.exe", "--headless wsl.exe -d  --exec /bin/true"),
                None,
            ),
            (xml("conhost.exe", "wsl.exe -d a;b --exec /bin/true"), None),
        ] {
            assert_eq!(task_distro(&xml), want, "{xml}");
        }
    }

    #[test]
    fn wsl_start_runs_the_command_in_the_distribution() {
        assert_eq!(
            wsl_start_args("Ubuntu", Starter::App),
            [
                "-d",
                "Ubuntu",
                "--exec",
                "/bin/sh",
                "-c",
                "PATH=$HOME/.local/bin:$PATH; exec spiffa start --app --unless-stopped"
            ]
        );
    }

    #[test]
    fn launcher_display() {
        assert_eq!(Launcher::WslTask.to_string(), "wsl task");
        assert_eq!(
            Launcher::Cli(PathBuf::from("/x/spiffa")).to_string(),
            "native /x/spiffa"
        );
        assert_eq!(Launcher::NotSetUp.to_string(), "not set up");
        assert_eq!(
            Launcher::Unsure(Some(PathBuf::from("/x/spiffa"))).to_string(),
            "native /x/spiffa, as Windows does not say whether the wsl task is there"
        );
    }
}
