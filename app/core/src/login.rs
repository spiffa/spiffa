//! Opening the app at login on macOS, where the app turns it on itself.

use std::path::Path;

/// Whether the app, whose program is `program`, has macOS open it at login as
/// it starts. The first time it does; from then on (`asked`) only while that is
/// still on (`on`), as macOS was told where the program was then: who turns it
/// off keeps it off. It does so only as an app that stays where it is.
pub fn opens_at_login(asked: bool, on: bool, program: &Path) -> bool {
    stays(program) && (on || !asked)
}

/// Whether `program` is of an app that stays where it is, so that what names it
/// finds it later: not opened in its `.dmg`, nor downloaded and not moved yet,
/// which macOS runs from a folder of its own, nor a program built for a try.
pub fn stays(program: &Path) -> bool {
    let has = |is: fn(&str) -> bool| {
        program
            .components()
            .any(|part| part.as_os_str().to_str().is_some_and(is))
    };
    has(|part| part.ends_with(".app"))
        && !has(|part| part == "AppTranslocation")
        && !program.starts_with("/Volumes")
}

#[cfg(test)]
mod tests {
    use super::*;

    const APP: &str = "/Applications/Spiffa.app/Contents/MacOS/spiffa-app";

    #[test]
    fn the_first_start_turns_it_on_and_no_other_does() {
        let opens = |asked, on| opens_at_login(asked, on, Path::new(APP));
        assert!(opens(false, false));
        // Turned off since.
        assert!(!opens(true, false));
        // On: told again, as the app may have moved.
        assert!(opens(true, true));
    }

    #[test]
    fn only_an_app_that_stays_opens_at_login() {
        for (program, want) in [
            (APP, true),
            (
                "/Users/u/Applications/Spiffa.app/Contents/MacOS/spiffa-app",
                true,
            ),
            ("/Volumes/Spiffa/Spiffa.app/Contents/MacOS/spiffa-app", false),
            (
                "/private/var/folders/x/T/AppTranslocation/1-2/d/Spiffa.app/Contents/MacOS/spiffa-app",
                false,
            ),
            ("/Users/u/spiffa/app/target/debug/spiffa-app", false),
        ] {
            for on in [false, true] {
                assert_eq!(
                    opens_at_login(false, on, Path::new(program)),
                    want,
                    "{program}"
                );
            }
        }
    }
}
