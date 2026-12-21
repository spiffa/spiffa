// The desktop app's own page, which its window shows while Spiffa does not answer: a section for each state, of which
// ../ui/fallback.js shows one, in the review page's components. app/tools/ui.mjs draws it once, into ../ui/index.html,
// so nothing here runs in the window. What fallback.js looks for: data-state, data-os and data-cli (what holds on one
// system, and where the app carries the spiffa command or not), data-if (what shows where the app says so) and data-say
// (words of the app's).
import { Button, Link, Spinner, Typography } from "@heroui/react";
import { CircleExclamation, CirclePause, CirclePlay, PlugConnection } from "@gravity-ui/icons";
import { StateCard } from "../../page/src/StateCard.jsx";

const HOMEPAGE = "https://spiffa.github.io/";

const Busy = ({ className }) => <Spinner size="sm" color="current" className={className} />;
// what is entered as it is, on one line; the app's own words may be long, as paths are, and wrap anywhere (fallback.js)
const Code = ({ children }) => <Typography.Code className="text-[0.93em] wrap-anywhere whitespace-nowrap">{children}</Typography.Code>;

// a line under the state's own
const Line = ({ children, ...rest }) => (
  <Typography.Paragraph size="sm" color="muted" align="center" className="max-w-md" {...rest}>
    {children}
  </Typography.Paragraph>
);

const Small = ({ children, ...rest }) => (
  <Typography.Paragraph size="xs" color="muted" align="center" className="max-w-md wrap-anywhere" {...rest}>
    {children}
  </Typography.Paragraph>
);

// The app's page cannot call the app: the button sends the window to `to` beside the page, which the app takes as the
// wish and never opens.
const Ask = ({ to, variant = "primary", children }) => (
  <form action={to} className="my-1">
    <Button type="submit" size="sm" variant={variant}>
      {children}
    </Button>
  </form>
);

// under a button that sets Spiffa up on Windows
const SecondSpiffa = () => (
  <Small>
    Already use Spiffa in WSL? Don't press this: run <Code>spiffa install</Code> in WSL, and this app opens that Spiffa. This button sets up a
    second Spiffa on Windows, with reviews of its own.
  </Small>
);

const State = ({ name, children, ...card }) => (
  <section data-state={name} hidden={name !== "starting"}>
    <StateCard titleAs="h1" {...card}>
      {children}
    </StateCard>
  </section>
);

const said = { className: "max-w-md font-mono wrap-anywhere" };

export default function Page() {
  return (
    <main className="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-6 px-4 py-10">
      <img src="logo-light.svg" alt="Spiffa" width="122" height="37" className="mx-auto dark:hidden" />
      <img src="logo-dark.svg" alt="Spiffa" width="122" height="37" className="mx-auto hidden dark:block" />
      <State name="starting" icon={Busy} title="Starting Spiffa" description="Your reviews show here as soon as it answers." />
      <State name="setting-up" icon={Busy} title="Setting up Spiffa" description="The first time, it downloads about 135 MB for thumbnails and previews.">
        <Small data-say="doing" />
      </State>
      <State name="not-set-up" icon={PlugConnection} title="Spiffa isn't set up">
        <Line data-cli="yes" hidden>
          This app has all it needs. Setting it up adds the <Code>spiffa</Code> command, connects the agents you have and starts Spiffa.
        </Line>
        <div data-cli="yes" hidden>
          <Ask to="setup">Set up Spiffa</Ask>
        </div>
        <div data-cli="yes" data-os="windows" hidden>
          <SecondSpiffa />
        </div>
        <Line data-cli="no" hidden>
          <Link href={HOMEPAGE} className="text-sm underline">
            Install Spiffa
          </Link>
          , then run <Code>spiffa install</Code> in a terminal.
        </Line>
        <Small data-cli="no" data-os="windows" hidden>
          If Spiffa runs in WSL, run <Code>spiffa install</Code> in a WSL terminal.
        </Small>
      </State>
      <State name="down" icon={CircleExclamation} tone="danger" title="Spiffa isn't answering" description="It was started, but did not answer in time. This window keeps trying every 30 seconds.">
        <Ask to="start">Try again</Ask>
        <Small>
          In a terminal, <Code>spiffa doctor</Code> says what is wrong.
        </Small>
        <Small data-os="windows" hidden>
          If Spiffa runs in WSL, run it in a WSL terminal.
        </Small>
      </State>
      <State name="failed" icon={CircleExclamation} tone="danger" title="Spiffa did not start">
        <Line data-say="why" />
        <Line data-say="do" />
        <Ask to="start">Try again</Ask>
        <div data-if="setup" data-cli="yes" className="flex flex-col items-center gap-1" hidden>
          <Ask to="setup" variant="secondary">
            Set up Spiffa on Windows
          </Ask>
          <SecondSpiffa />
        </div>
        <Small data-say="said" {...said} />
      </State>
      <State name="set-up-failed" icon={CircleExclamation} tone="danger" title="Spiffa could not be set up">
        <Line data-say="why" />
        <Line data-say="do" />
        <Ask to="setup">Try again</Ask>
        <Small data-say="said" {...said} />
      </State>
      <State
        name="stopped"
        icon={CirclePause}
        title="Spiffa is stopped"
        description={
          <>
            It was stopped with <Code>spiffa stop</Code>
            <span data-os="windows" hidden>
              , or WSL stopped (by <Code>wsl --shutdown</Code>, or when idle)
            </span>
            . Press Start to start it again.
          </>
        }
      >
        <Ask to="start">
          <CirclePlay aria-hidden />
          Start
        </Ask>
      </State>
    </main>
  );
}
