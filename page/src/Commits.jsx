import { Alert, Chip, EmptyState, Skeleton, Table } from "@heroui/react";
import { CodeCommit } from "@gravity-ui/icons";
import { short } from "./api.js";
import { fromLabel } from "./Compare.jsx";

const LOADING = [0, 1, 2].map((i) => ({ sha: `loading-${i}`, loading: true }));

// The item's commits at the version, which come with its diff, or in a comparison the commits the head has that the
// start commit lacks.
export default function Commits({ item, compare, drawn }) {
  if (drawn?.error) {
    return <p className="text-sm text-muted">{compare ? "Nothing to show for this comparison." : "No commits to show: the diff didn't load."}</p>;
  }
  const loading = !drawn?.commits;
  const from = compare && fromLabel(compare.from);
  const to = compare && short(drawn?.sha ?? item.headSha);
  const commits = drawn?.commits ?? LOADING;
  const empty = compare ? `No commits between ${from} and ${to}.` : `${item.head} has no commits that ${item.base} lacks.`;
  return (
    <div className="flex flex-col gap-4">
      {compare && drawn?.ancestor === false && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>{`${from} is not an ancestor of ${to}`}</Alert.Title>
            <Alert.Description>
              {`The branch was rebased since then, so the comparison also includes changes from the new base. The list shows the commits on ${to} that ${from} does not have.`}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}
      <Table aria-busy={loading || undefined}>
        <Table.ScrollContainer>
          <Table.Content aria-label="Commits">
            <Table.Header>
              <Table.Column isRowHeader>Message</Table.Column>
              <Table.Column className="w-32">Commit</Table.Column>
            </Table.Header>
            <Table.Body
              items={commits}
              renderEmptyState={() => (
                <EmptyState className="flex flex-col items-center gap-3 py-6 text-center">
                  <CodeCommit className="size-6 text-muted" aria-hidden />
                  <span className="text-sm text-muted">{empty}</span>
                </EmptyState>
              )}
            >
              {(c) => (
                <Table.Row id={c.sha}>
                  <Table.Cell className="break-words whitespace-normal">{c.loading ? <Skeleton className="h-4 w-72 rounded-lg" /> : c.subject}</Table.Cell>
                  <Table.Cell>
                    {c.loading ? (
                      <Skeleton className="h-6 w-20 rounded-full" />
                    ) : (
                      <Chip size="sm" variant="secondary">
                        <Chip.Label className="font-mono">{short(c.sha)}</Chip.Label>
                      </Chip>
                    )}
                  </Table.Cell>
                </Table.Row>
              )}
            </Table.Body>
          </Table.Content>
        </Table.ScrollContainer>
      </Table>
    </div>
  );
}
