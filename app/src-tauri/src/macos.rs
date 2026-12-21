//! What the app does on macOS alone: its Dock icon, downloads, and opening at
//! login.

use crate::{server_of, MAIN};
use objc2::MainThreadMarker;
use objc2_app_kit::NSApplication;
use objc2_foundation::{NSString, NSURL};
use objc2_service_management::{SMAppService, SMAppServiceStatus};
use spiffa_app_core::login::opens_at_login;
use spiffa_app_core::window::is_servers;
use std::collections::HashMap;
use std::fs;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;
use std::thread;
use std::time::Duration;
use tauri::menu::CheckMenuItem;
use tauri::webview::DownloadEvent;
use tauri::{App, AppHandle, Manager, Url, Webview, Window};
use tauri_plugin_autostart::ManagerExt;
use tauri_plugin_opener::OpenerExt;

/// How long a window takes to leave full screen, which macOS animates.
const LEAVES_FULL_SCREEN: Duration = Duration::from_millis(1200);
/// How long after the app came into the Dock it cannot be taken out: tao then
/// does nothing, as macOS would leave an icon behind.
const STAYS_IN_DOCK: Duration = Duration::from_millis(1100);

/// How often the window was shown: one that is shown again while it still leaves
/// full screen is not hidden after that.
static SHOWN: AtomicU64 = AtomicU64::new(0);

/// Shows the app's icon in the Dock, where it is while the window is, which is
/// shown now.
pub fn enter_dock(app: &AppHandle) {
    SHOWN.fetch_add(1, Ordering::SeqCst);
    in_dock(app, true);
    // taking the app out of the Dock, tao has its windows not hide with the
    // app, so that Cmd+H would do nothing from then on
    let _ = app.run_on_main_thread(|| {
        if let Some(main_thread) = MainThreadMarker::new() {
            for window in NSApplication::sharedApplication(main_thread).windows() {
                window.setCanHide(true);
            }
        }
    });
}

/// Takes the app's icon out of the Dock, again a moment later, when it came
/// just now (`STAYS_IN_DOCK`) and the window still does not show.
pub fn leave_dock(app: &AppHandle) {
    in_dock(app, false);
    let app = app.clone();
    thread::spawn(move || {
        thread::sleep(STAYS_IN_DOCK);
        let shown = app
            .get_webview_window(MAIN)
            .is_some_and(|window| window.is_visible().unwrap_or(true));
        if !shown {
            in_dock(&app, false);
        }
    });
}

fn in_dock(app: &AppHandle, shown: bool) {
    if let Err(error) = app.set_dock_visibility(shown) {
        log::warn!("the Dock icon could not change: {error}");
    }
}

/// Hides the window in the menu bar. One in full screen leaves that first, as
/// its Space would stay behind, black.
pub fn hide(window: &Window) {
    if !window.is_fullscreen().unwrap_or(false) {
        return hide_now(window);
    }
    let shown = SHOWN.load(Ordering::SeqCst);
    let _ = window.set_fullscreen(false);
    let window = window.clone();
    thread::spawn(move || {
        thread::sleep(LEAVES_FULL_SCREEN);
        if SHOWN.load(Ordering::SeqCst) == shown {
            hide_now(&window);
        }
    });
}

fn hide_now(window: &Window) {
    let _ = window.hide();
    leave_dock(window.app_handle());
}

/// Where the downloads that run are saved, by what they download: WebKit does
/// not tell as one ends.
#[derive(Default)]
struct Downloads(Mutex<HashMap<Url, PathBuf>>);

/// Saves what a page of the server downloads, which WebKit does only for an
/// app that takes it, in the user's Downloads folder, under a name that is not
/// there yet, as wry chooses it, and shows it in the Finder once it is there.
/// Nothing else is downloaded.
pub fn on_download(webview: Webview, event: DownloadEvent<'_>) -> bool {
    let app = webview.app_handle();
    let running = app.state::<Downloads>();
    let mut running = running.0.lock().unwrap_or_else(|held| held.into_inner());
    match event {
        DownloadEvent::Requested { url, destination } => {
            if !is_servers(server_of(app).as_ref(), &url) {
                log::warn!("a download that is not Spiffa's is refused: {url}");
                return false;
            }
            running.insert(url, destination.clone());
        }
        DownloadEvent::Finished { url, success, .. } => match running.remove(&url) {
            Some(file) if success => {
                log::info!("downloaded {}", file.display());
                if let Err(error) = app.opener().reveal_item_in_dir(&file) {
                    log::warn!("the Finder could not show it: {error}");
                }
            }
            _ => log::warn!("a download did not finish: {url}"),
        },
        _ => {}
    }
    true
}

/// The menu's **Open at Login**, which shows whether that is on.
struct LoginItem(CheckMenuItem<tauri::Wry>);

/// Makes the menu's **Open at Login**. The app's first start turns it on
/// (`opens_at_login`), and once that worked leaves the file `login-asked` in the
/// app's config folder to say so.
pub fn login_item(app: &App) -> tauri::Result<CheckMenuItem<tauri::Wry>> {
    app.manage(Downloads::default());
    let app = app.handle();
    let folder = app.path().app_config_dir()?;
    let asked = folder.join("login-asked");
    let first = !asked.exists();
    let program = std::env::current_exe()?;
    if opens_at_login(!first, is_asked(app), &program) && ask(app, true) && first {
        let marked = fs::create_dir_all(&folder).and_then(|()| fs::write(&asked, ""));
        if let Err(error) = marked {
            log::warn!("{} could not be written: {error}", asked.display());
        }
    }
    let item = CheckMenuItem::with_id(
        app,
        "login",
        "Open at Login",
        true,
        is_on(app),
        None::<&str>,
    )?;
    app.manage(LoginItem(item.clone()));
    Ok(item)
}

/// Turns opening at login on or off, whichever it is not. One that the user
/// turned off in System Settings only they turn on there, which this opens.
pub fn toggle_login(app: &AppHandle) {
    if is_asked(app) && !is_allowed(app) {
        let _ = app.run_on_main_thread(|| unsafe { SMAppService::openSystemSettingsLoginItems() });
    } else {
        ask(app, !is_asked(app));
    }
    show_login(app);
}

/// Has the menu show whether the app opens at login, which System Settings
/// may have changed.
pub fn show_login(app: &AppHandle) {
    let Some(item) = app.try_state::<LoginItem>() else {
        return;
    };
    if let Err(error) = item.0.set_checked(is_on(app)) {
        log::warn!("Open at Login could not change in the menu: {error}");
    }
}

fn is_on(app: &AppHandle) -> bool {
    is_asked(app) && is_allowed(app)
}

/// Whether macOS is asked to open the app at login: the LaunchAgent is there.
fn is_asked(app: &AppHandle) -> bool {
    app.autolaunch().is_enabled().unwrap_or_else(|error| {
        log::warn!("whether the app opens at login is not known: {error}");
        false
    })
}

/// Whether the user lets the LaunchAgent run, in System Settings under Login
/// Items.
fn is_allowed(app: &AppHandle) -> bool {
    let Ok(home) = app.path().home_dir() else {
        return true;
    };
    let name = &app.package_info().name;
    let file = home.join(format!("Library/LaunchAgents/{name}.plist"));
    let url = NSURL::fileURLWithPath(&NSString::from_str(&file.to_string_lossy()));
    let status = unsafe { SMAppService::statusForLegacyURL(&url) };
    status != SMAppServiceStatus::RequiresApproval
}

/// Has macOS open the app at login, or not any more, and tells whether that
/// worked.
fn ask(app: &AppHandle, on: bool) -> bool {
    let login = app.autolaunch();
    let (set, what) = if on {
        (login.enable(), "enabled")
    } else {
        (login.disable(), "disabled")
    };
    match set {
        Ok(()) => log::info!("open at login: {what}"),
        Err(error) => {
            log::warn!("open at login could not be {what}: {error}");
            return false;
        }
    }
    true
}
