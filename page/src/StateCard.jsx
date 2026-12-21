import { Card, Typography } from "@heroui/react";

// A module of its own, with nothing of the page's around it: the desktop app's own pages are drawn with it too
// (app/ui-src).

// a state's layout: its icon circle, title, line of text and action, centred
const STATE = "items-center gap-3 px-6 py-10 text-center";

function State({ icon: Icon, tone = "default", title, titleAs: Title = "h2", description, children }) {
  const circle = tone === "danger" ? "bg-danger-soft text-danger" : "bg-default text-muted";
  return (
    <>
      <span className={`grid size-10 place-items-center rounded-full ${circle}`}>
        <Icon className="size-5" aria-hidden />
      </span>
      <div className="flex max-w-md flex-col gap-1">
        <Title className="text-base font-medium">{title}</Title>
        {description && (
          <Typography.Paragraph size="sm" color="muted" align="center">
            {description}
          </Typography.Paragraph>
        )}
      </div>
      {children}
    </>
  );
}

// The one empty, not-found and failed state: a card with an icon circle, a title, a line of text and an action.
export const StateCard = (props) => (
  <Card className={STATE}>
    <State {...props} />
  </Card>
);

// The same state as the body of a card of its own, such as a file's, so there is no card in a card
export const StateBody = (props) => (
  <div className={`flex flex-col ${STATE}`}>
    <State {...props} />
  </div>
);
