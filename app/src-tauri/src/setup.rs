//! Setting Spiffa up with the `spiffa` command that came with the app: by the
//! page's **Set up Spiffa**, and on macOS as the app first starts.

use crate::launch::{self, no_window};
use crate::{server, tell};
use spiffa_app_core::launch::{expected_address, Started};
use spiffa_app_core::os::{child_path, Os};
use spiffa_app_core::setup::{self, failed, install_args, is_set_up};
use spiffa_app_core::watch::{Health, Input, StartOutcome, Starter};
use std::fs::{self, OpenOptions};
use std::io::{self, BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::thread;
use std::time::Duration;
use tauri::{AppHandle, Manager};

/// The command that the app carries, when it does: one built without has none.
pub fn own_command() -> Option<PathBuf> {
    let app = std::env::current_exe().ok()?;
    setup::own_command(Os::CURRENT, app.parent()?).filter(|command| command.is_file())
}

/// Sets Spiffa up and starts it, and has the window say what is done. One that
/// `spiffa install` starts itself, as on macOS, is there as soon as it answers:
/// what is downloaded last holds up nothing.
pub fn set_up(app: &AppHandle) -> Started {
    let Some(own) = own_command() else {
        return (StartOutcome::NotSetUp, None);
    };
    #[cfg(target_os = "macos")]
    {
        let asks = "macOS may ask for your password, to add the spiffa command.";
        tell(app, Input::Progress(asks.into()));
        crate::cli_path::link();
    }
    let window = app.clone();
    let ended = install(app, own, move |line| {
        tell(&window, Input::Progress(line.into()))
    });
    let expected = expected_address(std::env::var("SPIFFA_PORT").ok().as_deref());
    loop {
        let said = match ended.recv_timeout(Duration::from_secs(1)) {
            Ok(Ok(())) => break,
            Ok(Err(said)) => said,
            Err(RecvTimeoutError::Timeout) if server::health(&expected) != Health::Up => continue,
            Err(RecvTimeoutError::Timeout) => break,
            Err(RecvTimeoutError::Disconnected) => "spiffa install ended unheard".into(),
        };
        return (StartOutcome::Failed(failed(&said, &log_file(app))), None);
    }
    launch::start(Starter::Owner)
}

/// Runs `own`'s `spiffa install` beside all else, and tells how it ended: with
/// its last line when it failed. `says` gets each line as it comes.
pub fn install(
    app: &AppHandle,
    own: PathBuf,
    says: impl Fn(&str) + Send + 'static,
) -> Receiver<Result<(), String>> {
    let (tell_end, ended) = mpsc::channel();
    let app = app.clone();
    thread::spawn(move || {
        let mut last = String::new();
        let ran = run_install(&own, &log_file(&app), |line| {
            last = line.to_string();
            says(line);
        });
        match &ran {
            Ok(status) => log::info!("spiffa install exited {:?}", status.code()),
            Err(error) => log::warn!("{} could not be run: {error}", own.display()),
        }
        let end = match ran {
            Ok(status) if is_set_up(status.code()) => {
                #[cfg(target_os = "macos")]
                crate::cli_path::note(&app);
                Ok(())
            }
            Ok(status) if last.is_empty() => Err(status.to_string()),
            Ok(_) => Err(last),
            Err(error) => Err(format!("{} could not be run: {error}", own.display())),
        };
        let _ = tell_end.send(end);
    });
    ended
}

/// Runs `spiffa install`, with no console window, and appends what it says to
/// `log`, as Windows' installer does.
fn run_install(own: &Path, log: &Path, mut says: impl FnMut(&str)) -> io::Result<ExitStatus> {
    fs::create_dir_all(log.parent().unwrap_or(log))?;
    let mut log = OpenOptions::new().create(true).append(true).open(log)?;
    let (reader, writer) = io::pipe()?;
    let mut install = Command::new(own);
    install
        .args(install_args(Os::CURRENT))
        .stdin(Stdio::null())
        .stdout(writer.try_clone()?)
        .stderr(writer);
    if let Some(path) = child_path(
        Os::CURRENT,
        std::env::var_os("PATH").as_deref(),
        std::env::home_dir().as_deref(),
    ) {
        install.env("PATH", path);
    }
    no_window(&mut install);
    let mut running = install.spawn()?;
    drop(install); // and with it the pipe's other end, or no read would end
    for line in BufReader::new(reader).split(b'\n') {
        let line = line?;
        let line = String::from_utf8_lossy(&line);
        let line = line.trim();
        writeln!(log, "{line}")?;
        if !line.is_empty() {
            says(line);
        }
    }
    running.wait()
}

/// Where what `spiffa install` says goes: beside the app's own log.
fn log_file(app: &AppHandle) -> PathBuf {
    let folder = app.path().app_log_dir().unwrap_or_default();
    folder.join("installer.log")
}
