//! The Spiffa in WSL: the `Spiffa WSL` task, which starts WSL, and the `spiffa`
//! command in it.

use crate::launch::{no_window, read};
use crate::server;
use spiffa_app_core::launch::{
    expected_address, task_distro, task_listed, task_there, wsl_start_args, Started, WSL_TASK,
};
use spiffa_app_core::watch::{Health, Starter};
use spiffa_app_core::wsl::{self, is_running, Wsl};
use std::path::PathBuf;
use std::process::{Command, Output, Stdio};
use tauri::Url;

/// Whether Windows has the task (`task_there`): by its list of tasks, whose
/// names no language changes, else by its name. `Ok(None)` and what Windows
/// said where neither tells.
pub fn task_exists() -> Result<Option<bool>, String> {
    let output = run("schtasks.exe", &["/Query", "/FO", "CSV", "/NH"])?;
    let listed = task_listed(&String::from_utf8_lossy(&output.stdout), WSL_TASK);
    let there = task_there(listed, output.status.success(), || {
        let by_name = run("schtasks.exe", &["/Query", "/TN", WSL_TASK]);
        by_name.is_ok_and(|output| output.status.success())
    });
    if there.is_none() {
        let said = format!("Windows does not list its tasks: {}", said(&output));
        log::warn!("{said}");
        return Err(said);
    }
    Ok(there)
}

/// Starts the Spiffa in WSL for `starter` (`wsl::start`).
pub fn start(starter: Starter) -> Started {
    let expected = expected_address(std::env::var("SPIFFA_PORT").ok().as_deref());
    wsl::start(&Windows, starter, expected)
}

/// This Windows, and WSL on it.
struct Windows;

impl Wsl for Windows {
    fn health(&self, server: &Url) -> Health {
        server::health(server)
    }

    fn run_task(&self) -> Result<(), String> {
        let said = match run("schtasks.exe", &["/Run", "/TN", WSL_TASK]) {
            Ok(output) if output.status.success() => return Ok(()),
            Ok(output) => said(&output),
            Err(error) => error,
        };
        log::warn!("running the {WSL_TASK} task failed: {said}");
        Err(said)
    }

    fn distro(&self) -> Option<String> {
        let task = run("schtasks.exe", &["/Query", "/TN", WSL_TASK, "/XML"]);
        let task = task.map_or_else(|_| vec![], |output| output.stdout);
        // Windows writes it in UTF-16 or in the console's own code page
        let xml = String::from_utf8_lossy(&task).replace('\0', "");
        let distro = task_distro(&xml).map(String::from);
        if distro.is_none() {
            log::warn!("the {WSL_TASK} task names no distribution");
        }
        distro
    }

    fn runs(&self, distro: &str) -> Result<bool, String> {
        // with none that runs it fails, and says so in Windows' language
        let list = run("wsl.exe", &["--list", "--running", "--quiet"])?;
        Ok(is_running(&list.stdout, distro))
    }

    fn start(&self, distro: &str, starter: Starter) -> Result<Started, String> {
        let started =
            run("wsl.exe", &wsl_start_args(distro, starter)).and_then(|output| read(&output));
        if let Err(said) = &started {
            log::warn!("spiffa start in WSL: {said}");
        }
        started
    }
}

/// Runs a program of System32 with no console window.
fn run<S: AsRef<std::ffi::OsStr>>(name: &str, args: &[S]) -> Result<Output, String> {
    let root = std::env::var_os("SystemRoot").ok_or("SystemRoot is not set")?;
    let program = PathBuf::from(root).join("System32").join(name);
    let mut command = Command::new(&program);
    command.args(args).stdin(Stdio::null());
    no_window(&mut command);
    command
        .output()
        .map_err(|error| format!("{}: {error}", program.display()))
}

/// How a program ended and what it said.
fn said(output: &Output) -> String {
    format!(
        "{}: {}",
        output.status,
        String::from_utf8_lossy(&output.stderr).trim()
    )
}
