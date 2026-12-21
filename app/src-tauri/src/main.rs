// Spiffa's desktop app: a window on the spiffa server on this machine, with a
// tray icon, spiffa:// links and start at login. It owns and stops no server;
// when Spiffa does not answer, it starts it as it is installed here: by the
// `spiffa` command, or in WSL through the `Spiffa WSL` task; where none is, it
// sets one up with the command that it carries, when it does and is asked to.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

#[cfg(target_os = "macos")]
mod cli_path;
mod launch;
#[cfg(target_os = "macos")]
mod macos;
mod server;
mod setup;
#[cfg(windows)]
mod wsl;

use spiffa_app_core::badge::{self, Badge};
use spiffa_app_core::links::app_link;
use spiffa_app_core::os::Os;
use spiffa_app_core::watch::{Action, Health, Input, Page, Watch, SLOW};
use spiffa_app_core::window::{asks, fallback_page, in_window};
use std::sync::mpsc::{self, Receiver, Sender};
use std::sync::Mutex;
use std::thread;
use std::time::{Duration, Instant};
use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::TrayIconBuilder;
use tauri::webview::{NewWindowResponse, PageLoadEvent};
use tauri::{
    include_image, App, AppHandle, Manager, Url, WebviewUrl, WebviewWindowBuilder, WindowEvent,
};
use tauri_plugin_deep_link::DeepLinkExt;
use tauri_plugin_log::{Target, TargetKind, TimezoneStrategy};
use tauri_plugin_opener::OpenerExt;
use tauri_plugin_window_state::StateFlags;

/// The label of the app's one window, and the id of its tray icon.
const MAIN: &str = "main";
/// The tray's icons, by the names `badge::tray_icon_name` gives
/// (`tools/tray-icons.mjs` draws them).
#[cfg(not(target_os = "macos"))]
const TRAY_ICONS: [(&str, Image<'static>); 12] = [
    ("tray-0", include_image!("icons/tray/tray-0.png")),
    ("tray-1", include_image!("icons/tray/tray-1.png")),
    ("tray-2", include_image!("icons/tray/tray-2.png")),
    ("tray-3", include_image!("icons/tray/tray-3.png")),
    ("tray-4", include_image!("icons/tray/tray-4.png")),
    ("tray-5", include_image!("icons/tray/tray-5.png")),
    ("tray-6", include_image!("icons/tray/tray-6.png")),
    ("tray-7", include_image!("icons/tray/tray-7.png")),
    ("tray-8", include_image!("icons/tray/tray-8.png")),
    ("tray-9", include_image!("icons/tray/tray-9.png")),
    ("tray-9plus", include_image!("icons/tray/tray-9plus.png")),
    ("tray-down", include_image!("icons/tray/tray-down.png")),
];
#[cfg(target_os = "macos")]
const TRAY_ICONS: [(&str, Image<'static>); 2] = [
    ("tray-mac", include_image!("icons/tray/tray-mac.png")),
    (
        "tray-mac-down",
        include_image!("icons/tray/tray-mac-down.png"),
    ),
];
/// Whether the tray's icons are template images, which macOS' menu bar draws
/// in its own colour.
const TEMPLATE: bool = cfg!(target_os = "macos");
/// Start at login passes this, so that Spiffa starts in the tray, without a window.
const AUTOSTART: &str = "--autostart";
/// Whether WebView2 starts with WebGPU behind its flag. WebView2 158 gives the
/// page a WebGPU adapter without it (docs/desktop-app.md), so the window keeps
/// wry's own arguments.
#[cfg(windows)]
const WEBGPU: bool = false;

/// Where the watch learns from what it did not poll for: what the owner wants,
/// and how a start went. The app's state, so that every callback reaches it.
struct Events(Sender<Input>);

/// Has the watch learn `input`.
fn tell(app: &AppHandle, input: Input) {
    if let Some(events) = app.try_state::<Events>() {
        let _ = events.0.send(input);
    }
}

/// Where the app's Spiffa answers, as the watch last learnt it.
#[derive(Default)]
struct Server(Mutex<Option<Url>>);

/// Where the app's Spiffa answers, when that is known.
fn server_of(app: &AppHandle) -> Option<Url> {
    let server = app.try_state::<Server>()?;
    let server = server.0.lock().unwrap_or_else(|held| held.into_inner());
    server.clone()
}

fn main() {
    let app = tauri::Builder::default()
        // First, so that a second launch hands over its arguments and exits.
        .plugin(tauri_plugin_single_instance::init(|app, args, _cwd| {
            log::info!("another launch: {args:?}");
            reopen(app)
        }))
        .plugin(
            tauri_plugin_log::Builder::new()
                .clear_targets()
                .target(Target::new(TargetKind::LogDir {
                    file_name: Some("spiffa-app".into()),
                }))
                .level(log::LevelFilter::Info)
                .timezone_strategy(TimezoneStrategy::UseLocal)
                .build(),
        )
        .plugin(tauri_plugin_deep_link::init())
        .plugin(tauri_plugin_opener::init())
        // Without VISIBLE: a window hidden in the tray at quit still shows next time.
        .plugin(
            tauri_plugin_window_state::Builder::default()
                .with_state_flags(StateFlags::all() & !StateFlags::VISIBLE)
                .build(),
        )
        .on_window_event(|window, event| {
            // Closing hides the window in the tray.
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                #[cfg(target_os = "macos")]
                macos::hide(window);
                #[cfg(not(target_os = "macos"))]
                let _ = window.hide();
            }
        })
        .setup(move |app| {
            #[cfg(target_os = "macos")]
            if in_tray() {
                macos::leave_dock(app.handle());
            }
            // The launch starts Spiffa, which tells where it answers: the
            // window opens on the bundled page until then.
            let launched = Instant::now();
            let mut watch = Watch::new();
            let first = watch.step(Duration::ZERO, Input::Open);
            let (events, learned) = mpsc::channel();
            app.manage(Events(events));
            app.manage(Server::default());
            open_window(app)?;
            add_tray(app)?;
            #[cfg(windows)]
            launch::remove_old_commands();
            let watch_app = app.handle().clone();
            thread::spawn(move || watch_spiffa(&watch_app, watch, launched, first, learned));
            // A link that started the app, then each link while it runs.
            let started_by = app.deep_link().get_current().ok().flatten();
            for link in started_by.into_iter().flatten() {
                open_link(app.handle(), &link);
            }
            let handle = app.handle().clone();
            app.deep_link().on_open_url(move |event| {
                for link in event.urls() {
                    open_link(&handle, &link);
                }
            });
            Ok(())
        });
    // Windows' installer has the app start at log-on; on macOS the app does.
    #[cfg(target_os = "macos")]
    let app = app.plugin(tauri_plugin_autostart::init(
        tauri_plugin_autostart::MacosLauncher::LaunchAgent,
        Some(vec![AUTOSTART]),
    ));
    let app = app
        .build(tauri::generate_context!())
        .expect("error while running Spiffa");
    // Opened again while it runs, as from the Finder, it shows its window.
    #[cfg(target_os = "macos")]
    app.run(|app, event| {
        if let tauri::RunEvent::Reopen { .. } = event {
            reopen(app);
        }
    });
    #[cfg(not(target_os = "macos"))]
    app.run(|_, _| {});
}

/// Whether the app starts in the tray, without a window.
fn in_tray() -> bool {
    std::env::args().any(|arg| arg == AUTOSTART)
}

/// Polls Spiffa's health for ever, acting on what the watch answers: the window
/// shows its pages, and Spiffa is started when it asks, beside the polls, as that
/// takes as long as the server takes to start. After each health poll the tray
/// shows what waits for the owner. What else the watch learns (`tell`) is
/// stepped in from `learned` as it comes. `first` is what the watch answered to
/// the launch.
fn watch_spiffa(
    app: &AppHandle,
    mut watch: Watch,
    launched: Instant,
    first: Vec<Action>,
    learned: Receiver<Input>,
) {
    let mut actions = first;
    let mut polled = true;
    let mut next_poll = Instant::now() + SLOW;
    let mut badge_shown = None;
    let mut launch_started = false;
    loop {
        for action in actions {
            match action {
                Action::Start(starter) => {
                    let app = app.clone();
                    let launch = !std::mem::replace(&mut launch_started, true);
                    thread::spawn(move || {
                        let (outcome, server) = if launch {
                            launch::start_at_launch(&app)
                        } else {
                            launch::start(starter)
                        };
                        tell(&app, Input::Start(outcome, server));
                    });
                }
                Action::SetUp => {
                    let app = app.clone();
                    thread::spawn(move || {
                        let (outcome, server) = setup::set_up(&app);
                        tell(&app, Input::Start(outcome, server));
                    });
                }
                Action::Show(page) => show_page(app, &page),
                Action::PollIn(after) => next_poll = Instant::now() + after,
            }
        }
        if polled {
            let badge = match watch.server() {
                Some(server) if watch.is_up() => waiting(server),
                _ => Badge::Down,
            };
            if badge_shown.as_ref() != Some(&badge) {
                show_badge(app, &badge);
                badge_shown = Some(badge);
            }
            #[cfg(target_os = "macos")]
            macos::show_login(app);
        }
        // the app holds the sender as long as it runs, so only the time ends the wait
        let input = learned
            .recv_timeout(next_poll.saturating_duration_since(Instant::now()))
            .unwrap_or_else(|_| Input::Health(watch.server().map_or(Health::Down, server::health)));
        polled = matches!(input, Input::Health(_));
        actions = watch.step(launched.elapsed(), input);
        if let Some(server) = app.try_state::<Server>() {
            let mut server = server.0.lock().unwrap_or_else(|held| held.into_inner());
            *server = watch.server().cloned();
        }
    }
}

/// What waits for the owner in each project, by `GET /api/projects?listed=1`:
/// never an old number, so any answer but a readable 200 is `Unknown`.
fn waiting(server: &Url) -> Badge {
    match server::get(server, "/api/projects?listed=1") {
        Some((200, body)) => {
            badge::waiting_by_project(&body).map_or(Badge::Unknown, Badge::Waiting)
        }
        _ => Badge::Unknown,
    }
}

/// Sets the tray's icon, tooltip and, on macOS, title to `badge`.
fn show_badge(app: &AppHandle, badge: &Badge) {
    let tooltip = badge.tooltip();
    log::info!("badge: {tooltip}");
    let Some(tray) = app.tray_by_id(MAIN) else {
        return;
    };
    if let Err(error) = tray.set_icon_with_as_template(Some(tray_icon(badge)), TEMPLATE) {
        log::warn!("the tray icon could not change: {error}");
    }
    if let Err(error) = tray.set_title(badge::tray_title(Os::CURRENT, badge)) {
        log::warn!("the tray title could not change: {error}");
    }
    if let Err(error) = tray.set_tooltip(Some(tooltip)) {
        log::warn!("the tray tooltip could not change: {error}");
    }
}

/// The tray icon for `badge`.
fn tray_icon(badge: &Badge) -> Image<'static> {
    let name = badge::tray_icon_name(Os::CURRENT, badge);
    TRAY_ICONS
        .iter()
        .find(|(icon, _)| *icon == name)
        .map(|(_, image)| image.clone())
        .expect("a tray icon for every badge")
}

/// Where the window shows `page`: the server's page, or the bundled page's
/// state for it.
fn page_url(page: &Page) -> Url {
    match page {
        Page::Server(url) => url.clone(),
        own => fallback_page(Os::CURRENT, setup::own_command().is_some(), own)
            .expect("a bundled page for every other state"),
    }
}

/// Navigates the window to `page`, unless it is there already.
fn show_page(app: &AppHandle, page: &Page) {
    let url = page_url(page);
    log::info!("the window shows {url}");
    let Some(window) = app.get_webview_window(MAIN) else {
        return;
    };
    if window.url().is_ok_and(|current| current == url) {
        return;
    }
    if let Err(error) = window.navigate(url) {
        log::warn!("the window could not navigate: {error}");
    }
}

/// Opens the window on the bundled page, which says that Spiffa is starting.
fn open_window(app: &App) -> tauri::Result<()> {
    let start = WebviewUrl::External(page_url(&Page::Starting));
    let navigation_app = app.handle().clone();
    let new_window_app = app.handle().clone();
    let window = WebviewWindowBuilder::new(app, MAIN, start)
        .title("Spiffa")
        .inner_size(1280.0, 860.0)
        .visible(!in_tray())
        .on_navigation(move |url| {
            if let Some(asked) = asks(Os::CURRENT, url) {
                tell(&navigation_app, asked);
                return false;
            }
            let stays = in_window(Os::CURRENT, server_of(&navigation_app).as_ref(), url);
            if !stays {
                open_in_browser(&navigation_app, url);
            }
            stays
        })
        .on_new_window(move |url, _| {
            open_in_browser(&new_window_app, &url);
            NewWindowResponse::Deny
        })
        .on_page_load(|_, page| {
            if page.event() == PageLoadEvent::Finished {
                log::info!("the window loaded {}", page.url());
            }
        });
    #[cfg(windows)]
    let window = with_browser_args(app, window)?;
    // Windows' WebView2 saves downloads by itself, and shows them.
    #[cfg(target_os = "macos")]
    let window = window.on_download(macos::on_download);
    window.build()?;
    Ok(())
}

/// Gives WebView2 arguments of its own only when `browser_args` has some, and
/// then its own data folder, as WebView2 wants for other arguments:
/// `SPIFFA_APP_DEVTOOLS_PORT` names a devtools port for checks, none by default.
#[cfg(windows)]
fn with_browser_args<'a>(
    app: &App,
    window: WebviewWindowBuilder<'a, tauri::Wry, App>,
) -> tauri::Result<WebviewWindowBuilder<'a, tauri::Wry, App>> {
    let devtools_port = std::env::var("SPIFFA_APP_DEVTOOLS_PORT")
        .ok()
        .and_then(|port| port.parse().ok());
    Ok(
        match spiffa_app_core::webview::browser_args(WEBGPU, devtools_port) {
            Some(args) => window
                .additional_browser_args(&args)
                .data_directory(app.path().app_local_data_dir()?.join("webview")),
            None => window,
        },
    )
}

fn open_in_browser(app: &AppHandle, url: &Url) {
    if matches!(url.scheme(), "http" | "https") {
        let _ = app.opener().open_url(url.as_str(), None::<&str>);
    }
}

/// The tray icon and its menu. **Pair a device** sends the pairing card's
/// address to the watch, to open now or once Spiffa answers. The
/// icon is grey until the watch's first badge, and the first tooltip is the
/// bare name, which Windows keeps as the icon's name.
fn add_tray(app: &App) -> tauri::Result<()> {
    let open = MenuItem::with_id(app, "open", "Open Spiffa", true, None::<&str>)?;
    let pair = MenuItem::with_id(app, "pair", "Pair a device", true, None::<&str>)?;
    let quit = MenuItem::with_id(app, "quit", "Quit", true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&open, &pair, &PredefinedMenuItem::separator(app)?])?;
    #[cfg(target_os = "macos")]
    menu.append_items(&[
        &macos::login_item(app)?,
        &MenuItem::with_id(
            app,
            "cli",
            "Install the spiffa Command…",
            true,
            None::<&str>,
        )?,
        &PredefinedMenuItem::separator(app)?,
    ])?;
    menu.append(&quit)?;
    TrayIconBuilder::with_id(MAIN)
        .icon(tray_icon(&Badge::Down))
        .icon_as_template(TEMPLATE)
        .tooltip("Spiffa")
        .menu(&menu)
        .show_menu_on_left_click(true)
        .on_menu_event(move |app, event| match event.id.as_ref() {
            "open" => reopen(app),
            "pair" => {
                show(app);
                tell(app, Input::Link(badge::PAIR.into()));
            }
            #[cfg(target_os = "macos")]
            "login" => macos::toggle_login(app),
            // beside the menu, as macOS may ask for the password
            #[cfg(target_os = "macos")]
            "cli" => {
                thread::spawn(cli_path::link);
            }
            "quit" => app.exit(0),
            _ => {}
        })
        .build(app)?;
    Ok(())
}

/// Shows the window for a `spiffa://` link, and sends the server page it names
/// to the watch, to open now or once Spiffa answers. A link `app_link` refuses
/// only opens the window.
fn open_link(app: &AppHandle, link: &Url) {
    match app_link(link) {
        Some(page) => {
            show(app);
            tell(app, Input::Link(page));
        }
        None => {
            log::info!("a spiffa link that only opens the window: {link}");
            reopen(app);
        }
    }
}

/// The owner opens the window, which has Spiffa started when it is not up.
fn reopen(app: &AppHandle) {
    show(app);
    tell(app, Input::Open);
}

/// Brings the window to the front, also when it is hidden or minimised.
fn show(app: &AppHandle) {
    #[cfg(target_os = "macos")]
    macos::enter_dock(app);
    if let Some(window) = app.get_webview_window(MAIN) {
        let _ = window.unminimize();
        let _ = window.show();
        let _ = window.set_focus();
    }
}
