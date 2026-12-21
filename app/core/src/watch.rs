//! Finding Spiffa: what the window shows, when to poll the server's health and
//! when to start Spiffa, decided from health answers, how starts went and
//! links.

use std::time::Duration;
use url::Url;

/// How often health is polled while Spiffa starts.
pub const FAST: Duration = Duration::from_secs(2);
/// How often health is polled while Spiffa is up, down for long, or not set up.
pub const SLOW: Duration = Duration::from_secs(30);
/// How long after starting Spiffa, or after the server last said that it is
/// starting, the window says *Starting Spiffa* before it says Spiffa isn't
/// answering. A real log-on with WSL stopped is not timed yet; BOOT_WAIT stays
/// at least 3 times that time, and never under 90 s.
pub const BOOT_WAIT: Duration = Duration::from_secs(90);
/// How long the window says so while a start still runs, which may wait for
/// the owner, as for the password that macOS asks them for.
pub const START_WAIT: Duration = Duration::from_secs(10 * 60);
/// The least time between two starts while Spiffa stays down.
pub const START_AGAIN: Duration = Duration::from_secs(5 * 60);

/// What the window shows.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Page {
    /// A page of the spiffa server.
    Server(Url),
    /// The fallback page's `#starting`: Spiffa is starting.
    Starting,
    /// The fallback page's `#setting-up`: Spiffa is being set up, and what
    /// `spiffa install` said last.
    SettingUp(String),
    /// The fallback page's `#not-set-up`: there is no Spiffa here to start.
    NotSetUp,
    /// The fallback page's `#down`: Spiffa did not answer in time.
    Down,
    /// The fallback page's `#stopped`: the owner stopped Spiffa.
    Stopped,
    /// The fallback page's `#failed`: Spiffa did not start, and why, or
    /// `#set-up-failed`.
    Failed(Failure),
}

/// Why Spiffa does not run, as the owner is told. What to enter or open is
/// between backquotes.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Failure {
    /// A sentence.
    pub why: String,
    /// What to do about it.
    pub todo: String,
    /// The error itself.
    pub said: String,
    /// Whether it was setting Spiffa up that failed.
    pub setting_up: bool,
    /// Whether the page offers to set Spiffa up, as a second choice.
    pub offers_set_up: bool,
}

impl Failure {
    /// A start that failed: why, what to do and the error itself.
    pub fn new(why: &str, todo: &str, said: &str) -> Failure {
        Failure {
            why: why.into(),
            todo: todo.into(),
            said: said.into(),
            ..Failure::default()
        }
    }
}

/// For whom Spiffa is started.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Starter {
    /// For the owner, who launched the app, opened its window or a link, or
    /// pressed Start: also a Spiffa that they stopped.
    Owner,
    /// By the app itself, as Spiffa has ended while the app runs: not one
    /// that the owner stopped.
    App,
}

/// How starting Spiffa went.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum StartOutcome {
    /// It runs, or is starting: the server's health tells the rest.
    Started,
    /// There is no Spiffa here to start.
    NotSetUp,
    /// The owner stopped Spiffa, and the app's own start left it so.
    Stopped,
    /// It does not start, for this reason.
    Failed(Failure),
}

/// What a health poll found.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Health {
    /// The server is ready.
    Up,
    /// The server has its port and is not ready: it opens its database, say,
    /// which takes minutes when it migrates a big one.
    Starting,
    /// No server of Spiffa's answered, or where it answers is not known yet.
    Down,
}

/// What the watch learns.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Input {
    /// What a health poll found.
    Health(Health),
    /// How the start that a `Start` or a `SetUp` asked for went, and where the
    /// app's Spiffa answers, when that is known.
    Start(StartOutcome, Option<Url>),
    /// What the start that still runs does, when it sets Spiffa up.
    Progress(String),
    /// The owner wants to see Spiffa: they launched the app, opened its window
    /// or pressed Start.
    Open,
    /// The owner has the app set Spiffa up.
    SetUp,
    /// A page of the server that the owner opens, by its address below the
    /// server's, already checked by the caller.
    Link(String),
}

/// What the watch asks for.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Action {
    /// Start Spiffa, then step the watch with the outcome, whenever it comes:
    /// no other `Start` or `SetUp` is asked for before.
    Start(Starter),
    /// Set Spiffa up with the app's own command and start it, then step the
    /// watch with the outcome.
    SetUp,
    /// Show this page in the window.
    Show(Page),
    /// Poll health again after this long.
    PollIn(Duration),
}

/// The watch's state: what it shows, and what it is waiting for. Every time
/// in it is counted like `step`'s `now`.
#[derive(Debug, Default)]
pub struct Watch {
    /// Where the app's Spiffa answers, as the last start told.
    server: Option<Url>,
    shown: Option<Page>,
    /// Polls in a row that did not find the server ready while it is shown.
    failed_polls: u32,
    /// Whether the last poll found the server starting.
    starts_itself: bool,
    /// When Spiffa was last started, if it was.
    started: Option<Duration>,
    /// Whether the outcome of that start is still to come.
    start_runs: bool,
    /// When it was last started as the server had ended while it started.
    revived: Option<Duration>,
    /// Whether the owner wants Spiffa, which the server has not answered since
    /// and no start for them has followed. What they ask for while a start
    /// runs or the server starts is done once that has ended, however it did.
    wanted: bool,
    /// Whether they want it set up, once the start that runs has ended.
    sets_up: bool,
    /// When `BOOT_WAIT` and `START_WAIT` began: at the last start, or the last
    /// answer that the server is starting.
    waits_since: Duration,
    /// The newest link that the server has not answered since.
    pending: Option<String>,
}

impl Watch {
    /// A watch that shows nothing yet, and knows no server. Its first input is
    /// `Open`, as the app is launched.
    pub fn new() -> Watch {
        Watch::default()
    }

    /// Where to poll health; nowhere, which is `Down`, before a start told.
    pub fn server(&self) -> Option<&Url> {
        self.server.as_ref()
    }

    /// Whether the window shows the server: from a health answer that it is
    /// up until the second poll in a row that does not find it so.
    pub fn is_up(&self) -> bool {
        matches!(self.shown, Some(Page::Server(_)))
    }

    /// Takes in what happened at `now`, counted from the app's start, and
    /// answers what to do.
    pub fn step(&mut self, now: Duration, input: Input) -> Vec<Action> {
        match input {
            Input::Health(Health::Up) => self.answered(),
            Input::Health(Health::Starting) => self.still_starting(now),
            Input::Health(Health::Down) => self.failed(now),
            Input::Start(outcome, server) => self.start_went(now, outcome, server),
            Input::Progress(doing) => self.progress(doing),
            Input::Open => self.want(now),
            Input::SetUp => self.set_up(now),
            Input::Link(link) => self.link(now, link),
        }
    }

    fn answered(&mut self) -> Vec<Action> {
        self.failed_polls = 0;
        self.starts_itself = false;
        self.wanted = false;
        let link = self.pending.take();
        let mut actions = vec![];
        if !self.is_up() {
            let page = self.page(&link.unwrap_or_default());
            actions.extend(page.map(|page| self.show(page)));
        }
        actions.push(Action::PollIn(SLOW));
        actions
    }

    /// The server is there and not ready: it is waited for, however long it
    /// takes, and not started.
    fn still_starting(&mut self, now: Duration) -> Vec<Action> {
        self.waits_since = now;
        self.starts_itself = true;
        if self.is_up() && !self.missed_two() {
            return vec![Action::PollIn(SLOW)];
        }
        let mut actions = vec![];
        let being_set_up = self.start_runs && matches!(self.shown, Some(Page::SettingUp(_)));
        if self.shown != Some(Page::Starting) && !being_set_up {
            actions.push(self.show(Page::Starting));
        }
        actions.push(Action::PollIn(FAST));
        actions
    }

    fn failed(&mut self, now: Duration) -> Vec<Action> {
        let ended = std::mem::take(&mut self.starts_itself);
        if self.is_up() && !self.missed_two() {
            return vec![Action::PollIn(if self.wanted { FAST } else { SLOW })];
        }
        match self.shown {
            Some(Page::Server(_)) if self.wanted => self.start(now, Starter::Owner),
            Some(Page::Server(_)) | None => self.start(now, Starter::App),
            Some(Page::Starting | Page::SettingUp(_)) => self.not_yet(now, ended),
            Some(Page::Down | Page::Failed(_)) => self.try_again(now, START_AGAIN),
            // whether it is set up by now is a quick look
            Some(Page::NotSetUp) => self.try_again(now, SLOW),
            Some(Page::Stopped) => vec![Action::PollIn(SLOW)],
        }
    }

    /// No server answers while the window says that it starts. `ended` tells
    /// that it did start by the poll before, and has ended since.
    fn not_yet(&mut self, now: Duration, ended: bool) -> Vec<Action> {
        let setting_up = matches!(self.shown, Some(Page::SettingUp(_)));
        if self.start_runs {
            if setting_up || now <= self.waits_since + START_WAIT {
                return vec![Action::PollIn(FAST)];
            }
            return vec![self.show(Page::Down), Action::PollIn(SLOW)];
        }
        if self.wanted {
            return self.start(now, Starter::Owner);
        }
        // it crashed or was stopped, which a start tells: at once, but one that
        // crashes every time is not started for ever
        let ended = ended && self.revived.is_none_or(|at| now >= at + START_AGAIN);
        if ended || self.may_start(now, START_AGAIN) {
            self.revived = Some(now);
            return self.start(now, Starter::App);
        }
        if now > self.waits_since + BOOT_WAIT {
            return vec![self.show(Page::Down), Action::PollIn(SLOW)];
        }
        let mut actions = vec![];
        if setting_up {
            actions.push(self.show(Page::Starting));
        }
        actions.push(Action::PollIn(FAST));
        actions
    }

    /// Starts Spiffa again behind the page that says how it is, when the last
    /// start was `after` ago.
    fn try_again(&mut self, now: Duration, after: Duration) -> Vec<Action> {
        let mut actions = vec![];
        if self.may_start(now, after) {
            actions.push(self.ask_start(now, Starter::App));
        }
        actions.push(Action::PollIn(SLOW));
        actions
    }

    /// Counts a poll that did not find the server ready while it is shown:
    /// whether it is the second in a row.
    fn missed_two(&mut self) -> bool {
        self.failed_polls += 1;
        let two = self.failed_polls >= 2;
        if two {
            self.failed_polls = 0;
        }
        two
    }

    /// Whether Spiffa may be started while it stays down: when the last start
    /// was `after` ago, and none runs.
    fn may_start(&self, now: Duration, after: Duration) -> bool {
        !self.start_runs && self.started.is_none_or(|at| now >= at + after)
    }

    fn ask_start(&mut self, now: Duration, starter: Starter) -> Action {
        self.started = Some(now);
        self.start_runs = true;
        if starter == Starter::Owner {
            self.wanted = false;
        }
        Action::Start(starter)
    }

    /// Spiffa was not found: start it, unless a start still runs, and say
    /// that it is starting.
    fn start(&mut self, now: Duration, starter: Starter) -> Vec<Action> {
        self.waits_since = now;
        let mut actions = vec![];
        if !self.start_runs {
            actions.push(self.ask_start(now, starter));
        }
        actions.push(self.show(Page::Starting));
        actions.push(Action::PollIn(FAST));
        actions
    }

    fn start_went(
        &mut self,
        now: Duration,
        outcome: StartOutcome,
        server: Option<Url>,
    ) -> Vec<Action> {
        self.start_runs = false;
        let sets_up = std::mem::take(&mut self.sets_up);
        if server.is_some() {
            self.server = server;
        }
        // what the server itself says since tells more
        if self.is_up() || self.starts_itself {
            return vec![];
        }
        if sets_up && outcome != StartOutcome::Started {
            return vec![self.ask_set_up(now)];
        }
        let set_up_failed = |page: &Page| matches!(page, Page::Failed(why) if why.setting_up);
        let page = match outcome {
            StartOutcome::Started => {
                // setting it up may have taken long
                self.started = Some(now);
                self.waits_since = now;
                return vec![Action::PollIn(Duration::ZERO)];
            }
            StartOutcome::Stopped => Page::Stopped,
            StartOutcome::NotSetUp => Page::NotSetUp,
            StartOutcome::Failed(why) => Page::Failed(why),
        };
        if set_up_failed(&page) {
            self.wanted = false; // no start mends that
        }
        // they asked for it since that start began, or it was the app's own
        if self.wanted {
            return self.start(now, Starter::Owner);
        }
        // why it could not be set up tells more than that it is not
        let told = page == Page::NotSetUp && self.shown.as_ref().is_some_and(set_up_failed);
        if told || self.shown.as_ref() == Some(&page) {
            return vec![];
        }
        vec![self.show(page), Action::PollIn(SLOW)]
    }

    /// The start that runs sets Spiffa up, and does this by now.
    fn progress(&mut self, doing: String) -> Vec<Action> {
        if !self.start_runs || self.is_up() || self.starts_itself {
            return vec![];
        }
        vec![self.show(Page::SettingUp(doing))]
    }

    /// The owner has Spiffa set up: once, and after the start that still runs.
    fn set_up(&mut self, now: Duration) -> Vec<Action> {
        if self.is_up() || matches!(self.shown, Some(Page::SettingUp(_))) {
            return vec![];
        }
        let mut actions = vec![];
        if self.start_runs {
            self.sets_up = true;
        } else {
            actions.push(self.ask_set_up(now));
        }
        actions.push(self.show(Page::SettingUp(String::new())));
        actions.push(Action::PollIn(FAST));
        actions
    }

    fn ask_set_up(&mut self, now: Duration) -> Action {
        self.ask_start(now, Starter::Owner);
        Action::SetUp
    }

    /// The owner wants to see Spiffa. While it is up, the server is asked at
    /// once, as it may have ended since the last poll; while it is not, it is
    /// started, now or once the start that runs has ended without it.
    fn want(&mut self, now: Duration) -> Vec<Action> {
        self.wanted = true;
        match self.shown {
            Some(Page::Server(_)) => vec![Action::PollIn(Duration::ZERO)],
            Some(Page::Starting | Page::SettingUp(_)) => vec![],
            _ => self.start(now, Starter::Owner),
        }
    }

    /// A link opens at once while Spiffa is up, and, when it was not any more,
    /// again once it answers.
    fn link(&mut self, now: Duration, link: String) -> Vec<Action> {
        let mut actions = vec![];
        if self.is_up() {
            let page = self.page(&link);
            actions.extend(page.map(|page| self.show(page)));
        }
        self.pending = Some(link);
        actions.extend(self.want(now));
        actions
    }

    /// The page of the server at `link` below its address.
    fn page(&self, link: &str) -> Option<Page> {
        let server = self.server.as_ref()?;
        Some(Page::Server(server.join(link).ok()?))
    }

    fn show(&mut self, page: Page) -> Action {
        self.shown = Some(page.clone());
        Action::Show(page)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn base() -> Url {
        Url::parse("http://127.0.0.1:7531/").unwrap()
    }

    fn s(seconds: u64) -> Duration {
        Duration::from_secs(seconds)
    }

    fn at(link: &str) -> Page {
        Page::Server(base().join(link).unwrap())
    }

    /// The outcomes of a start, with the server's address where it is told.
    fn started() -> Input {
        Input::Start(StartOutcome::Started, Some(base()))
    }

    fn was_stopped() -> Input {
        Input::Start(StartOutcome::Stopped, Some(base()))
    }

    fn not_set_up() -> Input {
        Input::Start(StartOutcome::NotSetUp, None)
    }

    fn no_port() -> Failure {
        Failure {
            why: "no port".into(),
            ..Failure::default()
        }
    }

    fn failed() -> Input {
        Input::Start(StartOutcome::Failed(no_port()), Some(base()))
    }

    fn set_up_failed() -> Failure {
        Failure {
            why: "no".into(),
            setting_up: true,
            ..Failure::default()
        }
    }

    fn link(to: &str) -> Input {
        Input::Link(to.into())
    }

    const UP: Input = Input::Health(Health::Up);
    const DOWN: Input = Input::Health(Health::Down);
    const STARTING: Input = Input::Health(Health::Starting);

    fn shows(actions: &[Action]) -> Vec<Page> {
        actions
            .iter()
            .filter_map(|action| match action {
                Action::Show(page) => Some(page.clone()),
                _ => None,
            })
            .collect()
    }

    /// Who has Spiffa started, if anyone does.
    fn starts(actions: &[Action]) -> Option<Starter> {
        actions.iter().find_map(|action| match action {
            Action::Start(starter) => Some(*starter),
            _ => None,
        })
    }

    /// What the watch does when Spiffa is not up and is started.
    fn starting_for(starter: Starter) -> Vec<Action> {
        vec![
            Action::Start(starter),
            Action::Show(Page::Starting),
            Action::PollIn(FAST),
        ]
    }

    /// A watch of an app launched at 0 s, whose start has told of the server.
    fn launched() -> Watch {
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        watch.step(s(0), started());
        watch
    }

    /// A watch that saw the server up at 0 s.
    fn up() -> Watch {
        let mut watch = launched();
        watch.step(s(0), UP);
        watch
    }

    /// A watch that has shown `#down` since 92 s.
    fn down() -> Watch {
        let mut watch = launched();
        watch.step(s(92), DOWN);
        watch
    }

    /// A watch whose server has gone at 60 s, and whose start still runs.
    fn gone() -> Watch {
        let mut watch = up();
        watch.step(s(30), DOWN);
        watch.step(s(60), DOWN);
        watch
    }

    /// A watch that found at 61 s that the owner had stopped Spiffa.
    fn stopped() -> Watch {
        let mut watch = gone();
        watch.step(s(61), was_stopped());
        watch
    }

    /// A watch that found no Spiffa at 0 s.
    fn without_spiffa() -> Watch {
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        watch.step(s(0), not_set_up());
        watch
    }

    #[test]
    fn launching_starts_spiffa_and_goes_where_it_answers() {
        let mut watch = Watch::new();
        assert_eq!(watch.server(), None);
        assert_eq!(watch.step(s(0), Input::Open), starting_for(Starter::Owner));
        let elsewhere = Url::parse("http://127.0.0.1:7999/").unwrap();
        let actions = watch.step(
            s(1),
            Input::Start(StartOutcome::Started, Some(elsewhere.clone())),
        );
        assert_eq!(actions, vec![Action::PollIn(Duration::ZERO)]);
        assert_eq!(watch.server(), Some(&elsewhere));
        let actions = watch.step(s(1), UP);
        assert_eq!(
            actions,
            vec![Action::Show(Page::Server(elsewhere)), Action::PollIn(SLOW)]
        );
    }

    #[test]
    fn a_later_start_tells_another_address() {
        let mut watch = gone();
        let elsewhere = Url::parse("http://127.0.0.1:7999/").unwrap();
        watch.step(
            s(61),
            Input::Start(StartOutcome::Started, Some(elsewhere.clone())),
        );
        let actions = watch.step(s(61), UP);
        assert_eq!(shows(&actions), vec![Page::Server(elsewhere)]);
    }

    #[test]
    fn not_set_up_shows_its_page_until_it_is() {
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        let actions = watch.step(s(1), not_set_up());
        assert_eq!(
            actions,
            vec![Action::Show(Page::NotSetUp), Action::PollIn(SLOW)]
        );
        // It stays on the advice, also past BOOT_WAIT, and looks again.
        for t in (31..=331).step_by(30) {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(
                actions,
                vec![Action::Start(Starter::App), Action::PollIn(SLOW)],
                "at {t} s"
            );
            assert!(watch.step(s(t), not_set_up()).is_empty(), "at {t} s");
        }
        watch.step(s(361), DOWN);
        watch.step(s(361), started());
        assert_eq!(shows(&watch.step(s(361), UP)), vec![at("")]);
    }

    #[test]
    fn a_start_that_fails_says_why_at_once() {
        let why = || Page::Failed(no_port());
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        assert_eq!(
            watch.step(s(1), failed()),
            vec![Action::Show(why()), Action::PollIn(SLOW)]
        );
        for t in (31..=271).step_by(30) {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(actions, vec![Action::PollIn(SLOW)], "at {t} s");
        }
        // It is tried again behind the page, which stays.
        let actions = watch.step(s(301), DOWN);
        assert_eq!(
            actions,
            vec![Action::Start(Starter::App), Action::PollIn(SLOW)]
        );
        assert!(watch.step(s(302), failed()).is_empty());
        let actions = watch.step(s(331), UP);
        assert_eq!(shows(&actions), vec![at("")]);
    }

    #[test]
    fn slow_boot_shows_down_then_server() {
        let mut watch = launched();
        for t in (2..=90).step_by(2) {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(actions, vec![Action::PollIn(FAST)], "at {t} s");
        }
        let actions = watch.step(s(91), DOWN);
        assert_eq!(
            actions,
            vec![Action::Show(Page::Down), Action::PollIn(SLOW)]
        );
        for t in [121, 151, 181] {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(actions, vec![Action::PollIn(SLOW)], "at {t} s");
        }
        let actions = watch.step(s(200), UP);
        assert_eq!(actions, vec![Action::Show(at("")), Action::PollIn(SLOW)]);
    }

    #[test]
    fn start_runs_again_only_after_five_minutes() {
        let mut watch = launched();
        let mut runs = vec![];
        let mut t = 2;
        while t <= 700 {
            let actions = watch.step(s(t), DOWN);
            if let Some(starter) = starts(&actions) {
                assert_eq!(starter, Starter::App);
                runs.push(t);
                watch.step(s(t), started());
            }
            t += if t < 92 { 2 } else { 30 };
        }
        // Down from 92 s, polled every 30 s: 302 s is the first poll at least
        // START_AGAIN after 0 s, and 602 s the first after 302 s.
        assert_eq!(runs, vec![302, 602]);
    }

    #[test]
    fn one_failed_poll_while_up_does_nothing() {
        let mut watch = up();
        assert_eq!(watch.step(s(30), DOWN), vec![Action::PollIn(SLOW)]);
        // An answer in between starts the count again.
        watch.step(s(60), UP);
        assert_eq!(watch.step(s(90), DOWN), vec![Action::PollIn(SLOW)]);
    }

    #[test]
    fn two_failed_polls_while_up_show_starting_and_start() {
        let mut watch = up();
        watch.step(s(30), DOWN);
        assert_eq!(watch.step(s(60), DOWN), starting_for(Starter::App));
        // The boot wait counts from this start.
        watch.step(s(60), started());
        assert!(shows(&watch.step(s(150), DOWN)).is_empty());
        assert_eq!(shows(&watch.step(s(152), DOWN)), vec![Page::Down]);
    }

    #[test]
    fn a_server_that_is_starting_is_waited_for_and_not_started() {
        let mut watch = launched();
        // However long it takes, as while it migrates a big database.
        for t in (2..=600).step_by(2) {
            let actions = watch.step(s(t), STARTING);
            assert_eq!(actions, vec![Action::PollIn(FAST)], "at {t} s");
        }
        assert!(!watch.is_up());
        assert_eq!(shows(&watch.step(s(602), UP)), vec![at("")]);
    }

    #[test]
    fn the_boot_wait_counts_from_the_last_starting_answer() {
        let mut watch = launched();
        watch.step(s(80), STARTING);
        // It has ended, and is started once more.
        watch.step(s(82), DOWN);
        watch.step(s(82), started());
        watch.step(s(100), STARTING);
        assert_eq!(watch.step(s(190), DOWN), vec![Action::PollIn(FAST)]);
        assert_eq!(shows(&watch.step(s(191), DOWN)), vec![Page::Down]);
    }

    #[test]
    fn a_server_that_ends_as_it_starts_is_started_by_the_app() {
        let mut watch = launched();
        watch.step(s(400), STARTING);
        let actions = watch.step(s(402), DOWN);
        assert_eq!(starts(&actions), Some(Starter::App));
        watch.step(s(402), started());
        // It ends again: no more than one start in START_AGAIN.
        watch.step(s(404), STARTING);
        assert_eq!(watch.step(s(406), DOWN), vec![Action::PollIn(FAST)]);
    }

    #[test]
    fn a_server_that_is_stopped_as_it_starts_is_shown_as_stopped() {
        let mut watch = launched();
        watch.step(s(2), STARTING);
        assert_eq!(watch.step(s(4), DOWN), starting_for(Starter::App));
        let actions = watch.step(s(5), was_stopped());
        assert_eq!(shows(&actions), vec![Page::Stopped]);
    }

    /// What the owner asks for while Spiffa starts is done once that start has
    /// ended, however it ends.
    #[test]
    fn what_is_asked_for_during_a_start_is_done_after_it() {
        let asked = || [Input::Open, link("a/char-06")];
        for ask in asked() {
            // The server started slowly, and was stopped or crashed.
            let mut watch = launched();
            watch.step(s(2), STARTING);
            assert!(starts(&watch.step(s(3), ask.clone())).is_none());
            watch.step(s(4), STARTING);
            assert_eq!(watch.step(s(6), DOWN), starting_for(Starter::Owner));

            // It had ended before they asked, and no poll had told.
            let mut watch = launched();
            watch.step(s(2), STARTING);
            watch.step(s(3), ask.clone());
            assert_eq!(watch.step(s(4), DOWN), starting_for(Starter::Owner));
            // For that once.
            watch.step(s(5), started());
            watch.step(s(5), STARTING);
            let actions = watch.step(s(7), DOWN);
            assert_eq!(starts(&actions), Some(Starter::App), "{ask:?}");

            // The start had ended, and no server answers.
            let mut watch = launched();
            watch.step(s(2), ask.clone());
            assert_eq!(watch.step(s(4), DOWN), starting_for(Starter::Owner));

            // The start itself ends without a server.
            for outcome in [failed(), was_stopped(), not_set_up()] {
                let mut watch = Watch::new();
                watch.step(s(0), Input::Open);
                watch.step(s(1), ask.clone());
                let actions = watch.step(s(2), outcome.clone());
                assert_eq!(actions, starting_for(Starter::Owner), "{outcome:?}");
                // Asked for once, it is started once.
                let actions = watch.step(s(3), outcome.clone());
                assert_eq!(starts(&actions), None, "{outcome:?}");
                assert_eq!(shows(&actions).len(), 1, "{outcome:?}");
            }
        }
        // The link opens then.
        let mut watch = launched();
        watch.step(s(2), STARTING);
        watch.step(s(3), link("a/char-06"));
        watch.step(s(4), DOWN);
        watch.step(s(5), started());
        assert_eq!(shows(&watch.step(s(5), UP)), vec![at("a/char-06")]);
    }

    #[test]
    fn a_start_that_waits_for_the_owner_is_still_starting() {
        // macOS asks for a password, and nobody is there.
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        for t in (2..=600).step_by(2) {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(actions, vec![Action::PollIn(FAST)], "at {t} s");
        }
        assert_eq!(shows(&watch.step(s(602), DOWN)), vec![Page::Down]);
        // BOOT_WAIT counts from when the start has ended.
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        watch.step(s(200), started());
        assert!(shows(&watch.step(s(290), DOWN)).is_empty());
        assert_eq!(shows(&watch.step(s(291), DOWN)), vec![Page::Down]);
    }

    #[test]
    fn setting_up_shows_what_it_does_and_then_spiffa() {
        let doing = |what: &str| Action::Show(Page::SettingUp(what.into()));
        let mut watch = without_spiffa();
        assert_eq!(
            watch.step(s(5), Input::SetUp),
            vec![Action::SetUp, doing(""), Action::PollIn(FAST)]
        );
        // Once, also when the button is pressed twice.
        assert!(watch.step(s(5), Input::SetUp).is_empty());
        for (t, line) in [(6, "Added to your PATH"), (700, "Downloading")] {
            let actions = watch.step(s(t), Input::Progress(line.into()));
            assert_eq!(actions, vec![doing(line)]);
            assert_eq!(watch.step(s(t), DOWN), vec![Action::PollIn(FAST)]);
        }
        assert_eq!(
            watch.step(s(800), started()),
            vec![Action::PollIn(Duration::ZERO)]
        );
        // It has not answered yet.
        assert_eq!(
            watch.step(s(800), DOWN),
            vec![Action::Show(Page::Starting), Action::PollIn(FAST)]
        );
        assert_eq!(shows(&watch.step(s(802), UP)), vec![at("")]);
        // What it still does shows no more.
        let late = Input::Progress("Downloaded".into());
        assert!(watch.step(s(803), late).is_empty());
    }

    #[test]
    fn setting_up_waits_for_the_start_that_runs() {
        let mut watch = without_spiffa();
        watch.step(s(30), DOWN); // whether it is set up by now
        let actions = watch.step(s(30), Input::SetUp);
        assert_eq!(
            actions,
            vec![
                Action::Show(Page::SettingUp(String::new())),
                Action::PollIn(FAST)
            ]
        );
        assert_eq!(watch.step(s(31), not_set_up()), vec![Action::SetUp]);
        assert!(watch.step(s(31), Input::SetUp).is_empty());
        // It is, so there is nothing to set up.
        let mut watch = without_spiffa();
        watch.step(s(30), DOWN);
        watch.step(s(30), Input::SetUp);
        assert!(!watch.step(s(31), started()).contains(&Action::SetUp));
        watch.step(s(31), UP);
        assert!(watch.is_up());
        assert!(watch.step(s(32), Input::SetUp).is_empty());
    }

    #[test]
    fn a_failed_set_up_says_why_until_the_owner_tries_again() {
        let mut watch = without_spiffa();
        watch.step(s(5), Input::SetUp);
        // A link waits, and no start mends a set-up that failed.
        assert!(watch.step(s(6), link("a/char-06")).is_empty());
        let failed = Input::Start(StartOutcome::Failed(set_up_failed()), None);
        let actions = watch.step(s(7), failed);
        assert_eq!(
            actions,
            vec![
                Action::Show(Page::Failed(set_up_failed())),
                Action::PollIn(SLOW)
            ]
        );
        // The app looks whether it is set up by now, and leaves the reason.
        let actions = watch.step(s(307), DOWN);
        assert_eq!(starts(&actions), Some(Starter::App));
        assert!(watch.step(s(308), not_set_up()).is_empty());
        let actions = watch.step(s(310), Input::SetUp);
        assert_eq!(actions.first(), Some(&Action::SetUp));
        watch.step(s(320), started());
        assert_eq!(shows(&watch.step(s(320), UP)), vec![at("a/char-06")]);
    }

    #[test]
    fn the_first_start_of_the_app_may_set_up() {
        // On macOS the start of the launch does.
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        let actions = watch.step(s(1), Input::Progress("Installing".into()));
        assert_eq!(shows(&actions), vec![Page::SettingUp("Installing".into())]);
    }

    #[test]
    fn a_server_that_starts_again_keeps_the_page_for_one_poll() {
        let mut watch = up();
        assert_eq!(watch.step(s(30), STARTING), vec![Action::PollIn(SLOW)]);
        assert!(watch.is_up());
        let actions = watch.step(s(60), STARTING);
        assert_eq!(
            actions,
            vec![Action::Show(Page::Starting), Action::PollIn(FAST)]
        );
        assert!(!watch.is_up());
    }

    #[test]
    fn a_server_that_starts_by_itself_is_shown_as_starting() {
        let mut failed_to_start = launched();
        failed_to_start.step(s(92), DOWN);
        for mut watch in [down(), stopped(), failed_to_start] {
            let actions = watch.step(s(120), STARTING);
            assert_eq!(
                actions,
                vec![Action::Show(Page::Starting), Action::PollIn(FAST)]
            );
        }
    }

    #[test]
    fn what_a_late_start_tells_gives_way_to_the_server() {
        for late in [not_set_up(), was_stopped(), failed()] {
            // It is up again.
            let mut watch = gone();
            watch.step(s(62), UP);
            assert!(watch.step(s(63), late.clone()).is_empty(), "{late:?}");
            assert!(watch.is_up());
            // It says that it is starting.
            let mut watch = gone();
            watch.step(s(62), STARTING);
            assert!(watch.step(s(63), late.clone()).is_empty(), "{late:?}");
            let actions = watch.step(s(64), STARTING);
            assert_eq!(actions, vec![Action::PollIn(FAST)], "{late:?}");
        }
    }

    #[test]
    fn one_start_at_a_time() {
        // `spiffa start` may take long: until its outcome is known, nothing
        // more is started.
        let mut watch = Watch::new();
        watch.step(s(0), Input::Open);
        for t in (2..=900).step_by(2) {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(starts(&actions), None, "at {t} s");
        }
        assert_eq!(starts(&watch.step(s(900), Input::Open)), None);
        // Nor when the server came back and went again meanwhile.
        let mut watch = gone();
        watch.step(s(62), UP);
        watch.step(s(92), DOWN);
        let actions = watch.step(s(122), DOWN);
        assert_eq!(
            actions,
            vec![Action::Show(Page::Starting), Action::PollIn(FAST)]
        );
        watch.step(s(123), failed());
        assert_eq!(starts(&watch.step(s(400), DOWN)), Some(Starter::App));
    }

    #[test]
    fn link_while_up_shows_it_at_once() {
        let mut watch = up();
        let actions = watch.step(s(5), link("a/char-06#t-ab12"));
        // The server is asked at once, as it may have ended since the last poll.
        assert_eq!(
            actions,
            vec![
                Action::Show(at("a/char-06#t-ab12")),
                Action::PollIn(Duration::ZERO)
            ]
        );
        // It is there: the link is opened, and opens no second time.
        watch.step(s(5), UP);
        watch.step(s(35), DOWN);
        watch.step(s(65), DOWN);
        watch.step(s(66), started());
        assert_eq!(shows(&watch.step(s(66), UP)), vec![at("")]);
    }

    #[test]
    fn link_just_after_the_server_ended_opens_once_it_is_back() {
        let mut watch = up();
        watch.step(s(5), link("a/char-06"));
        assert_eq!(watch.step(s(5), DOWN), vec![Action::PollIn(FAST)]);
        assert_eq!(watch.step(s(7), DOWN), starting_for(Starter::Owner));
        watch.step(s(8), started());
        assert_eq!(shows(&watch.step(s(8), UP)), vec![at("a/char-06")]);
    }

    #[test]
    fn pending_link_opens_when_up() {
        let mut watch = launched();
        assert!(watch.step(s(3), link("a/char-05")).is_empty());
        assert!(watch.step(s(4), link("a/char-06")).is_empty());
        let actions = watch.step(s(6), UP);
        assert_eq!(
            actions,
            vec![Action::Show(at("a/char-06")), Action::PollIn(SLOW)]
        );
    }

    #[test]
    fn link_while_down_starts_spiffa_and_opens() {
        for mut watch in [down(), without_spiffa(), stopped()] {
            let actions = watch.step(s(100), link("devices?pair=1"));
            assert_eq!(actions, starting_for(Starter::Owner));
            watch.step(s(101), started());
            let actions = watch.step(s(101), UP);
            assert_eq!(shows(&actions), vec![at("devices?pair=1")]);
        }
    }

    #[test]
    fn pending_link_outlives_the_boot_wait() {
        let mut watch = down();
        watch.step(s(100), link("devices?pair=1"));
        watch.step(s(100), started());
        let actions = watch.step(s(101) + BOOT_WAIT, DOWN);
        assert_eq!(shows(&actions), vec![Page::Down]);
        assert_eq!(shows(&watch.step(s(400), UP)), vec![at("devices?pair=1")]);
    }

    #[test]
    fn a_stopped_spiffa_stays_stopped() {
        let mut watch = gone();
        assert_eq!(
            watch.step(s(61), was_stopped()),
            vec![Action::Show(Page::Stopped), Action::PollIn(SLOW)]
        );
        for t in (91..=3601).step_by(30) {
            let actions = watch.step(s(t), DOWN);
            assert_eq!(actions, vec![Action::PollIn(SLOW)], "at {t} s");
        }
        // A command started it.
        assert_eq!(shows(&watch.step(s(3631), UP)), vec![at("")]);
    }

    #[test]
    fn opening_the_window_starts_spiffa() {
        for mut watch in [stopped(), down(), without_spiffa()] {
            assert_eq!(
                watch.step(s(100), Input::Open),
                starting_for(Starter::Owner)
            );
            // Once is enough.
            assert!(watch.step(s(101), Input::Open).is_empty());
            watch.step(s(101), started());
            assert!(watch.step(s(102), Input::Open).is_empty());
        }
    }

    #[test]
    fn opening_the_window_while_the_app_tries_starts_a_stopped_spiffa() {
        let mut watch = gone();
        assert!(watch.step(s(60), Input::Open).is_empty());
        let actions = watch.step(s(61), was_stopped());
        assert_eq!(actions, starting_for(Starter::Owner));
        // For that once: stopped again, it stays so.
        watch.step(s(62), started());
        watch.step(s(62), UP);
        watch.step(s(92), DOWN);
        watch.step(s(122), DOWN);
        let actions = watch.step(s(123), was_stopped());
        assert_eq!(shows(&actions), vec![Page::Stopped]);
    }

    #[test]
    fn opening_the_window_looks_whether_spiffa_is_still_there() {
        let mut watch = up();
        let now = vec![Action::PollIn(Duration::ZERO)];
        assert_eq!(watch.step(s(10), Input::Open), now);
        assert_eq!(watch.step(s(10), UP), vec![Action::PollIn(SLOW)]);
        // It was stopped a moment ago: one poll may fail, two in a row tell.
        assert_eq!(watch.step(s(20), Input::Open), now);
        assert_eq!(watch.step(s(20), DOWN), vec![Action::PollIn(FAST)]);
        assert_eq!(watch.step(s(22), DOWN), starting_for(Starter::Owner));
    }

    #[test]
    fn is_up_follows_what_is_shown() {
        let mut watch = launched();
        assert!(!watch.is_up());
        watch.step(s(0), UP);
        assert!(watch.is_up());
        watch.step(s(30), DOWN);
        assert!(watch.is_up());
        watch.step(s(60), DOWN);
        assert!(!watch.is_up());
    }
}
