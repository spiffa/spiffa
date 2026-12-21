//! The arguments the app's WebView2 starts with.

/// wry's own WebView2 arguments, which any arguments the app gives replace.
const WRY_DEFAULTS: &str = "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection";

/// The WebView2 arguments for WebGPU behind its flag and a devtools port for
/// checks, after wry's defaults; `None` when neither is wanted, so that the
/// window keeps wry's own.
pub fn browser_args(webgpu: bool, devtools_port: Option<u16>) -> Option<String> {
    if !webgpu && devtools_port.is_none() {
        return None;
    }
    let mut args = WRY_DEFAULTS.to_string();
    if webgpu {
        args.push_str(" --enable-unsafe-webgpu");
    }
    if let Some(port) = devtools_port {
        args.push_str(&format!(" --remote-debugging-port={port}"));
    }
    Some(args)
}

#[cfg(test)]
mod tests {
    use super::*;

    const DEFAULTS: &str = "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection";

    #[test]
    fn none_without_flags() {
        assert_eq!(browser_args(false, None), None);
    }

    #[test]
    fn webgpu_repeats_wry_defaults() {
        assert_eq!(
            browser_args(true, None).as_deref(),
            Some("--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection --enable-unsafe-webgpu")
        );
    }

    #[test]
    fn devtools_port_alone_still_repeats_defaults() {
        assert_eq!(
            browser_args(false, Some(9770)),
            Some(format!("{DEFAULTS} --remote-debugging-port=9770"))
        );
    }

    #[test]
    fn both_flags_in_order() {
        assert_eq!(
            browser_args(true, Some(9770)),
            Some(format!(
                "{DEFAULTS} --enable-unsafe-webgpu --remote-debugging-port=9770"
            ))
        );
    }
}
