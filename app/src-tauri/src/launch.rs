//! Starting Spiffa, and learning where it answers.

use spiffa_app_core::launch::{
    answer, cli_candidates, first_to_run, pick, prefer, start_command, unsure, Launcher, Prefer,
    Started,
};
use spiffa_app_core::os::Os;
use spiffa_app_core::watch::{Failure, StartOutcome, Starter};
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

/// The start as the app is launched, which on macOS may set Spiffa up.
#[cfg(target_os = "macos")]
pub use crate::cli_path::start as start_at_launch;
#[cfg(not(target_os = "macos"))]
pub fn start_at_launch(_: &tauri::AppHandle) -> Started {
    start(Starter::Owner)
}

/// Starts Spiffa for `starter` in the way there is one here (`launch::pick`),
/// or the one `SPIFFA_APP_START` forces, and logs it as
/// `start <launcher>: <outcome>`. One that runs is left as it is, and tells
/// where it answers. It returns once that is known, which takes some seconds
/// when the server takes long to start.
pub fn start(starter: Starter) -> Started {
    let prefer = prefer(std::env::var("SPIFFA_APP_START").ok().as_deref());
    // where Windows does not say whether it has the task, why
    let (wsl_task, not_said) = match wsl_task(prefer) {
        Ok(there) => (there, String::new()),
        Err(said) => (None, said),
    };
    let commands = commands();
    let launcher = pick(Os::CURRENT, prefer, wsl_task, commands.first().cloned());
    let (launcher, started) = match launcher {
        Launcher::WslTask => (launcher, start_wsl(starter)),
        Launcher::Cli(_) => run_start(commands, starter),
        Launcher::NotSetUp => (launcher, (StartOutcome::NotSetUp, None)),
        Launcher::Unsure(_) => {
            let (_, (outcome, server)) = run_start(commands, starter);
            let has_own = crate::setup::own_command().is_some();
            (launcher, (unsure(outcome, &not_said, has_own), server))
        }
    };
    log::info!("start {launcher}: {:?}", started.0);
    started
}

/// Whether the `Spiffa WSL` task is there; not asked when only the `spiffa`
/// command may start Spiffa. An error says why that is not known.
#[cfg(windows)]
fn wsl_task(prefer: Option<Prefer>) -> Result<Option<bool>, String> {
    if prefer == Some(Prefer::Native) {
        return Ok(Some(false));
    }
    crate::wsl::task_exists()
}

#[cfg(not(windows))]
fn wsl_task(_: Option<Prefer>) -> Result<Option<bool>, String> {
    Ok(Some(false))
}

#[cfg(windows)]
fn start_wsl(starter: Starter) -> Started {
    crate::wsl::start(starter)
}

#[cfg(not(windows))]
fn start_wsl(_: Starter) -> Started {
    (StartOutcome::NotSetUp, None)
}

/// Removes the `spiffa` commands that the installer found in use and renamed,
/// but for those that still are.
#[cfg(windows)]
pub fn remove_old_commands() {
    let Ok(app) = std::env::current_exe() else {
        return;
    };
    let cli = app.parent().map(|folder| folder.join("cli"));
    for file in cli.into_iter().flat_map(std::fs::read_dir).flatten() {
        let Ok(file) = file else { continue };
        let old = spiffa_app_core::launch::is_old_command(&file.file_name().to_string_lossy());
        if old && std::fs::remove_file(file.path()).is_ok() {
            log::info!("removed {}", file.path().display());
        }
    }
}

/// The `spiffa` commands that are there, the one to use first.
pub fn commands() -> Vec<PathBuf> {
    let app = std::env::current_exe().unwrap_or_default();
    let folder = app.parent().unwrap_or(Path::new(""));
    let mut commands = cli_candidates(
        Os::CURRENT,
        std::env::var_os("PATH").as_deref(),
        folder,
        std::env::home_dir().as_deref(),
    );
    commands.retain(|path| path.is_file());
    commands
}

/// Has the first of `commands` that runs start Spiffa, with no console window.
fn run_start(commands: Vec<PathBuf>, starter: Starter) -> (Launcher, Started) {
    let ran = first_to_run(commands, |command| {
        let mut start = start_command(
            Os::CURRENT,
            command,
            starter,
            std::env::var_os("PATH").as_deref(),
            std::env::home_dir().as_deref(),
        );
        no_window(&mut start);
        let ran = start.output();
        if let Err(error) = &ran {
            log::warn!("{} could not be run: {error}", command.display());
        }
        ran
    });
    match ran {
        None => (Launcher::NotSetUp, (StartOutcome::NotSetUp, None)),
        Some((command, Err(error))) => {
            let said = format!("{} could not be run: {error}", command.display());
            (Launcher::Cli(command), (no_command(&said), None))
        }
        Some((command, Ok(output))) => {
            let started = read(&output).unwrap_or_else(|said| {
                (
                    no_command(&format!("{} start: {said}", command.display())),
                    None,
                )
            });
            (Launcher::Cli(command), started)
        }
    }
}

/// A `spiffa` command that does not tell how Spiffa is, as one that is broken or
/// from before the app asked.
fn no_command(said: &str) -> StartOutcome {
    let why = "The spiffa command did not say how Spiffa is.";
    StartOutcome::Failed(Failure::new(why, "Update Spiffa, then try again.", said))
}

/// Has Windows open no console window for `command`.
pub fn no_window(command: &mut Command) {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        use windows_sys::Win32::System::Threading::CREATE_NO_WINDOW;
        command.creation_flags(CREATE_NO_WINDOW);
    }
    #[cfg(not(windows))]
    let _ = command;
}

/// What `spiffa start --app` told, or what its program said instead. What it
/// said on the side is in the log.
pub fn read(output: &Output) -> Result<Started, String> {
    let side = String::from_utf8_lossy(&output.stderr);
    let side = side.trim();
    match answer(&String::from_utf8_lossy(&output.stdout)) {
        Some(started) => {
            if !side.is_empty() {
                log::info!("spiffa start: {side}");
            }
            Ok(started)
        }
        None => Err(format!("{}: {side}", output.status)),
    }
}
