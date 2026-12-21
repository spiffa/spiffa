//! What the app's bundles are made from: Tauri's config for each system, the
//! macOS icon and the additions to its Info.plist.

use serde_json::Value;
use std::path::PathBuf;

fn source(name: &str) -> PathBuf {
    PathBuf::from(concat!(env!("CARGO_MANIFEST_DIR"), "/../src-tauri")).join(name)
}

fn read(name: &str) -> Vec<u8> {
    let path = source(name);
    std::fs::read(&path).unwrap_or_else(|error| panic!("{}: {error}", path.display()))
}

fn config(name: &str) -> Value {
    serde_json::from_slice(&read(name)).unwrap_or_else(|error| panic!("{name}: {error}"))
}

#[test]
fn identifier_and_targets() {
    let base = config("tauri.conf.json");
    assert_eq!(base["identifier"], "com.timokorkalainen.spiffa");
    // Each system's own config has what is its alone.
    for (key, value) in [
        ("targets", &base["bundle"]["targets"]),
        ("windows", &base["bundle"]["windows"]),
        ("macOS", &base["bundle"]["macOS"]),
    ] {
        assert!(value.is_null(), "tauri.conf.json has bundle.{key}");
    }

    let windows = config("tauri.windows.conf.json");
    assert_eq!(windows["bundle"]["targets"], serde_json::json!(["nsis"]));
    let nsis = &windows["bundle"]["windows"]["nsis"];
    assert_eq!(nsis["installMode"], "currentUser");
    let hooks = nsis["installerHooks"].as_str().unwrap();
    assert!(source(hooks).is_file(), "{hooks}");
    // The installer's words, which the function that makes an update of it is in.
    let words = nsis["customLanguageFiles"]["English"].as_str().unwrap();
    let words = String::from_utf8(read(words)).unwrap();
    let hooks = String::from_utf8(read(hooks)).unwrap();
    let function = hooks
        .lines()
        .find_map(|line| line.strip_prefix("!define MUI_CUSTOMFUNCTION_GUIINIT "))
        .unwrap();
    assert!(words.contains(&format!("Function {function}\n")));

    let macos = config("tauri.macos.conf.json");
    assert_eq!(
        macos["bundle"]["targets"],
        serde_json::json!(["app", "dmg"])
    );
    assert_eq!(macos["bundle"]["macOS"]["minimumSystemVersion"], "13.0");
    assert_eq!(macos["bundle"]["macOS"]["hardenedRuntime"], true);

    // A build for a try is another app to the system, beside the installed one.
    let dev = config("tauri.dev.conf.json");
    assert_eq!(dev["identifier"], "com.timokorkalainen.spiffa.dev");
    assert_ne!(dev["productName"], base["productName"]);
}

#[test]
fn every_icon_exists() {
    let base = config("tauri.conf.json");
    let icons = base["bundle"]["icon"].as_array().unwrap();
    for icon in icons {
        let icon = icon.as_str().unwrap();
        assert!(source(icon).is_file(), "{icon}");
    }
    for kind in [".ico", ".icns"] {
        assert!(
            icons
                .iter()
                .any(|icon| icon.as_str().unwrap().ends_with(kind)),
            "no {kind}"
        );
    }
}

#[test]
fn icns_holds_the_png_sizes() {
    let icns = read("icons/icon.icns");
    let number = |at: usize| u32::from_be_bytes(icns[at..at + 4].try_into().unwrap());
    assert_eq!(&icns[..4], b"icns");
    assert_eq!(number(4) as usize, icns.len());
    let mut found = vec![];
    let mut at = 8;
    while at < icns.len() {
        let kind = String::from_utf8(icns[at..at + 4].to_vec()).unwrap();
        // The PNG's signature, its first chunk's length and IHDR, then its size.
        assert_eq!(&icns[at + 8..at + 16], b"\x89PNG\r\n\x1a\n", "{kind}");
        assert_eq!(&icns[at + 20..at + 24], b"IHDR", "{kind}");
        assert_eq!(number(at + 24), number(at + 28), "{kind} is square");
        found.push((kind, number(at + 24)));
        at += number(at + 4) as usize;
    }
    assert_eq!(at, icns.len());
    let want = [
        ("ic07", 128),
        ("ic08", 256),
        ("ic09", 512),
        ("ic10", 1024),
        ("ic11", 32),
        ("ic12", 64),
        ("ic13", 256),
        ("ic14", 512),
    ];
    assert_eq!(found, want.map(|(kind, size)| (kind.to_string(), size)));
}

#[test]
fn info_plist_allows_local_networking_only() {
    let plist = String::from_utf8(read("Info.plist")).unwrap();
    let words: Vec<&str> = plist.split_whitespace().collect();
    assert!(words
        .concat()
        .contains("<key>NSAllowsLocalNetworking</key><true/>"));
    for wider in ["NSAllowsArbitraryLoads", "NSExceptionDomains"] {
        assert!(!plist.contains(wider), "{wider}");
    }
}

/// The licence files that a bundle with the `spiffa` command carries, each
/// from the top folder.
fn licences(resources: &Value) {
    for name in ["LICENSE", "NOTICE", "THIRD_PARTY.md"] {
        let from = format!("../../{name}");
        assert_eq!(resources[&from], name);
        assert!(source(&from).is_file(), "{from}");
    }
}

#[test]
fn with_cli_config_maps_cli() {
    let resources = &config("tauri.with-cli.conf.json")["bundle"]["resources"];
    assert_eq!(resources["cli/"], "cli/");
    licences(resources);
    assert_eq!(resources.as_object().unwrap().len(), 4);
}

#[test]
fn macos_cli_config_adds_the_external_binary() {
    let bundle = &config("tauri.macos-cli.conf.json")["bundle"];
    assert_eq!(
        bundle["externalBin"],
        serde_json::json!(["binaries/spiffa"])
    );
    licences(&bundle["resources"]);
    assert_eq!(bundle["resources"].as_object().unwrap().len(), 3);
    // The app's own program stays spiffa-app: macOS' file system takes Spiffa
    // and spiffa for one name.
    for name in ["tauri.conf.json", "tauri.macos.conf.json"] {
        assert!(config(name)["mainBinaryName"].is_null(), "{name}");
    }
}

#[test]
fn the_installer_and_the_app_name_the_old_command_alike() {
    let hooks = String::from_utf8(read("windows/hooks.nsh")).unwrap();
    assert!(hooks.contains("\\cli\\spiffa-$0.old"));
    assert!(spiffa_app_core::launch::is_old_command("spiffa-123.old"));
    for other in ["spiffa.exe", "spiffa.old", "x-1.old", "spiffa-1.exe"] {
        assert!(!spiffa_app_core::launch::is_old_command(other), "{other}");
    }
}

#[test]
fn the_app_has_no_ipc() {
    assert!(!source("capabilities").exists());
    let csp = &config("tauri.conf.json")["app"]["security"]["csp"];
    assert!(csp.as_str().unwrap().starts_with("default-src 'self';"));
}
