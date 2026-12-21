//! The `spiffa` command that the macOS app carries: its link on the `PATH`, and
//! setting Spiffa up with it, as the Windows installer does.

use crate::{launch, setup};
use spiffa_app_core::cli_path::{
    first_start_due, is_an_apps, link_as_administrator, link_plan, Existing, LinkPlan, PATH_LINK,
};
use spiffa_app_core::launch::Started;
use spiffa_app_core::login::stays;
use spiffa_app_core::watch::{StartOutcome, Starter};
use std::fmt;
use std::fs;
use std::io;
use std::os::unix::fs::symlink;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::thread;
use tauri::{AppHandle, Manager};

/// What came of linking the command.
enum LinkOutcome {
    Created,
    Kept,
    Replaced,
    /// Something that the app did not make is there.
    LeftAlone,
    /// The user did not give the password.
    Declined,
    Failed(String),
}

impl fmt::Display for LinkOutcome {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            LinkOutcome::Created => write!(f, "Created"),
            LinkOutcome::Kept => write!(f, "Kept"),
            LinkOutcome::Replaced => write!(f, "Replaced"),
            LinkOutcome::LeftAlone => write!(f, "LeftAlone"),
            LinkOutcome::Declined => write!(f, "Declined"),
            LinkOutcome::Failed(why) => write!(f, "Failed: {why}"),
        }
    }
}

/// Links the app's command into `/usr/local/bin`, and logs what came of it.
/// macOS asks for the password where the folder is an administrator's.
pub fn link() {
    let Some(own) = setup::own_command() else {
        log::info!("this app carries no spiffa command");
        return;
    };
    let outcome = link_to(&own);
    log::info!("spiffa command: {outcome}");
}

fn link_to(own: &Path) -> LinkOutcome {
    let link = Path::new(PATH_LINK);
    let existing = match fs::symlink_metadata(link) {
        Err(error) if error.kind() == io::ErrorKind::NotFound => Existing::Missing,
        Err(error) => return LinkOutcome::Failed(error.to_string()),
        Ok(_) => fs::read_link(link).map_or(Existing::Other, Existing::LinkTo),
    };
    let made = match link_plan(&existing, own) {
        LinkPlan::Keep => return LinkOutcome::Kept,
        LinkPlan::LeaveAlone => return LinkOutcome::LeftAlone,
        LinkPlan::Create => LinkOutcome::Created,
        LinkPlan::Replace => LinkOutcome::Replaced,
    };
    // beside it and renamed, so that there is a whole link at any moment
    let new = link.with_extension("new");
    let _ = fs::remove_file(&new);
    if symlink(own, &new)
        .and_then(|()| fs::rename(&new, link))
        .is_ok()
    {
        return made;
    }
    let _ = fs::remove_file(&new);
    let asked = Command::new("/usr/bin/osascript")
        .args(link_as_administrator(own))
        .stdin(Stdio::null())
        .output();
    match asked {
        Err(error) => LinkOutcome::Failed(error.to_string()),
        Ok(output) if output.status.success() => made,
        Ok(output) => {
            let said = String::from_utf8_lossy(&output.stderr);
            if said.contains("(-128)") {
                return LinkOutcome::Declined;
            }
            LinkOutcome::Failed(said.trim().to_string())
        }
    }
}

/// Starts Spiffa as the app is launched. The first start of each version of
/// the app puts its command on the `PATH` and runs `spiffa install` with it,
/// unless there is another `spiffa`, such as one built from source, whose Spiffa
/// that is then. Where Spiffa was not set up, the window says so meanwhile; else
/// that holds up nothing.
pub fn start(app: &AppHandle) -> Started {
    let before = launch::start(Starter::Owner);
    let Some(own) = first_start(app) else {
        return before;
    };
    if before.0 == StartOutcome::NotSetUp {
        return setup::set_up(app);
    }
    let app = app.clone();
    thread::spawn(move || {
        link();
        setup::install(&app, own, |_| {});
    });
    before
}

/// The app's command, when this is the first start of this version that is to
/// set Spiffa up with it.
fn first_start(app: &AppHandle) -> Option<PathBuf> {
    let own = setup::own_command()?;
    let noted = fs::read_to_string(noted_in(app)?).ok();
    let version = app.package_info().version.to_string();
    if !first_start_due(noted.as_deref(), &version) || !stays(&own) {
        return None;
    }
    let real = |path: &PathBuf| fs::canonicalize(path).unwrap_or(path.clone());
    let another = launch::commands()
        .into_iter()
        .find(|command| *command != own && !is_an_apps(&real(command)));
    if let Some(another) = another {
        log::info!(
            "another spiffa is at {}: the first start leaves it",
            another.display()
        );
        note(app);
        return None;
    }
    Some(own)
}

/// The file that says which version's first start was.
fn noted_in(app: &AppHandle) -> Option<PathBuf> {
    Some(app.path().app_config_dir().ok()?.join("cli-installed"))
}

/// Notes that this version's first start is done: `spiffa install` worked, or
/// there is nothing for it to do. Else the next start tries again.
pub fn note(app: &AppHandle) {
    let Some(file) = noted_in(app) else { return };
    let folder = file.parent().unwrap_or(&file);
    let version = app.package_info().version.to_string();
    if let Err(error) = fs::create_dir_all(folder).and_then(|()| fs::write(&file, version)) {
        log::warn!("{} could not be written: {error}", file.display());
    }
}
