import { useEffect, useRef, useState } from "react";
import { Alert, Button, Chip, Description, FieldError, Form, Header, Input, Label, ListBox, Popover, ScrollShadow, Spinner, TextField } from "@heroui/react";
import { CodeCommit, CodeCompare, Link as LinkIcon } from "@gravity-ui/icons";
import { relativeTime, short } from "./api.js";
import { AlertActions, pending } from "./ui.jsx";
import { versionWords } from "./VersionPicker.jsx";
import { assetName } from "./project.js";

// The start commit as the page names it: short once the server resolved it, else as it was given (v2, a ref)
export const fromLabel = (from) => (/^[0-9a-f]{40}$/.test(from) ? short(from) : from);

// The earlier version (or the recorded head) a comparison starts from: `heads` are the item's head in each version,
// newest first, as {version, sha, seen}
const headOf = (heads, from) => heads.find((h) => `v${h.version}` === from || h.sha === from);

// marks the row of what is compared now, in both pickers
const ComparingChip = () => (
  <Chip size="sm" color="accent" variant="soft" className="ms-auto">
    Comparing
  </Chip>
);

// A code review's comparison picker, opened by its trigger (`children`): type a commit id, or pick an earlier version.
// `heads` are the item's head in each version, newest first; `shown` the version on screen and `head` its head.
// `onCompare(from)` loads the comparison, is false when it was dropped, and throws the server's message when the commit
// does not exist; `onCancel` drops a comparison still loading when the popover closes without it.
export function ComparePopover({ item, heads, shown, head, compare, onCompare, onCancel, children }) {
  const [isOpen, setIsOpen] = useState(false);
  const [value, setValue] = useState("");
  const [error, setError] = useState(null);
  const [checking, setChecking] = useState(false);
  // the versions before the one on screen, newest first, each head once (a branch can come back to an earlier head),
  // without the one on screen
  const listed = new Set([head]);
  const earlier = heads.filter((h) => h.version < shown && !listed.has(h.sha) && listed.add(h.sha));
  const current = compare && headOf(heads, compare.from);
  // a closed popover forgets what was typed, its error, and the comparison it was loading
  const setOpen = (open) => {
    if (!open) {
      setValue("");
      setError(null);
      setChecking(false);
      onCancel();
    }
    setIsOpen(open);
  };
  const run = async (raw) => {
    const from = raw.trim();
    if (!from) return setError("Enter a commit id.");
    if (from.startsWith("-")) return setError(`${from} is not a commit id.`);
    setChecking(true);
    setError(null);
    try {
      if (await onCompare(from)) setOpen(false);
      else setChecking(false);
    } catch (e) {
      setError(e.message);
      setChecking(false);
    }
    return undefined;
  };
  return (
    <Popover isOpen={isOpen} onOpenChange={setOpen}>
      {children}
      <Popover.Content placement="bottom end" className="w-88 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog>
          <Popover.Heading>Compare with an earlier commit</Popover.Heading>
          <p className="mt-1 text-sm text-muted">{`Shows what changed from that version or commit to ${item.name} here.`}</p>
          <Form
            validationBehavior="aria"
            className="mt-4 flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              run(value);
            }}
          >
            <TextField
              isInvalid={Boolean(error)}
              value={value}
              onChange={(v) => {
                setValue(v);
                setError(null);
              }}
            >
              <Label>Commit</Label>
              <Input autoFocus variant="secondary" className="font-mono" placeholder="e.g. 3f2a9c1" autoComplete="off" spellCheck={false} />
              <FieldError>{error}</FieldError>
            </TextField>
            <div className="flex justify-end gap-2">
              <Button size="sm" variant="tertiary" onPress={() => setOpen(false)}>
                Cancel
              </Button>
              <Button size="sm" type="submit" isPending={checking}>
                {pending("Compare")}
              </Button>
            </div>
          </Form>
          {earlier.length > 0 && (
            <ScrollShadow size={24} className="-mx-2 mt-4 max-h-64 overflow-y-auto">
              <ListBox aria-label="Earlier versions" selectionMode="none" onAction={(from) => run(String(from))}>
                <ListBox.Section>
                  <Header>Earlier versions</Header>
                  {earlier.map((h) => (
                    <ListBox.Item key={h.version} id={`v${h.version}`} textValue={`v${h.version}`}>
                      <CodeCommit className="size-4 shrink-0 text-muted" aria-hidden />
                      <div className="flex min-w-0 flex-col">
                        <Label elementType="span">
                          {`v${h.version} `}
                          <span className="font-mono text-muted">{short(h.sha)}</span>
                        </Label>
                        <Description>{`Seen ${relativeTime(h.seen)}`}</Description>
                      </div>
                      {current?.sha === h.sha && <ComparingChip />}
                    </ListBox.Item>
                  ))}
                </ListBox.Section>
              </ListBox>
            </ScrollShadow>
          )}
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}

// Tells onInView whether the Alert in `ref` is on screen below the header, where the header chip takes over.
function useInView(ref, onInView) {
  useEffect(() => {
    const top = document.querySelector("header")?.offsetHeight ?? 0;
    const observer = new IntersectionObserver(([e]) => onInView(e.isIntersecting), { rootMargin: `-${top}px 0px 0px 0px` });
    observer.observe(ref.current);
    return () => {
      observer.disconnect();
      onInView(true);
    };
  }, [ref, onInView]);
}

// Above the tabs while comparing: what is compared with what, or why it can't be, with Change and Show full PR.
// One Alert for both, so its Change popover stays open when a failed comparison is changed into one that works.
// `onInView` hears whether it is on screen below the header, where the header chip takes over.
export function CompareAlert({ compare, drawn, item, heads, shown, head, onCompare, onCancel, onLeave, onInView }) {
  const ref = useRef(null);
  useInView(ref, onInView);
  const failed = Boolean(drawn?.error);
  const from = fromLabel(compare.from);
  const to = short(drawn?.sha ?? compare.to ?? item.headSha);
  // when Spiffa first saw the head the comparison starts from
  const seen = headOf(heads, compare.from)?.seen;
  const commits = drawn?.commits?.length;
  const facts = [
    commits !== undefined && `${commits} ${commits === 1 ? "commit" : "commits"}`,
    seen && `head seen ${relativeTime(seen)}`,
    drawn?.ancestor === false && "includes changes from the new base",
  ].filter(Boolean);
  return (
    <div ref={ref} className="mt-6">
      <Alert status={failed ? "danger" : "accent"} className="flex-wrap">
        <Alert.Indicator>{failed ? undefined : <CodeCompare aria-hidden />}</Alert.Indicator>
        <Alert.Content className="basis-0">
          <Alert.Title>{failed ? `Can't compare from ${from}` : `Changes since ${from}`}</Alert.Title>
          <Alert.Description>
            {failed ? (
              drawn.error
            ) : (
              <>
                <span className="font-mono">{from}</span>
                {" → "}
                <span className="font-mono">{to}</span>
                {facts.map((f) => ` · ${f}`)}
              </>
            )}
          </Alert.Description>
        </Alert.Content>
        <AlertActions>
          <ComparePopover item={item} heads={heads} shown={shown} head={head} compare={compare} onCompare={onCompare} onCancel={onCancel}>
            <Button size="sm" variant="tertiary" data-compare-change>
              Change
            </Button>
          </ComparePopover>
          <Button size="sm" variant="secondary" onPress={onLeave}>
            Show full PR
          </Button>
        </AlertActions>
      </Alert>
    </div>
  );
}

// In the sticky header while comparing and the Alert above the tabs is scrolled away, so the mode shows deep in a long diff
export function CompareChip({ loading = false, children }) {
  return (
    <Chip size="sm" color="accent" variant="soft">
      {loading ? <Spinner color="current" size="sm" className="size-3" /> : <CodeCompare width={12} aria-hidden />}
      <Chip.Label>{children}</Chip.Label>
    </Chip>
  );
}

// "v1", or "char-06/head v3" for a version of another asset
export const vsLabel = (slug, vs) => (vs.slug === slug ? `v${vs.n}` : `${assetName(vs.slug)} v${vs.n}`);

// Any other kind's comparison picker, opened by its trigger (`children`): another version of this asset (drafts only
// while the picker shows them), or a linked asset. `onPick({slug, n})` compares with it; n is 0 for a linked asset's
// newest version. `vs` is the version compared now, and `vsNewest` the newest version of its asset once known.
export function VersionsPopover({ asset, shown, drafts, links, vs, vsNewest, onPick, children }) {
  const [isOpen, setIsOpen] = useState(false);
  const versions = asset.versions.filter((v) => v.number !== shown && (drafts || !v.draft));
  // a row names a version by its number, a link to an asset's newest by 0: that one is compared when it is the newest
  const comparing = (slug, n) => Boolean(vs) && vs.slug === slug && vs.n === (n || vsNewest);
  const pick = (key) => {
    const [slug, n] = String(key).split("@");
    setIsOpen(false);
    onPick({ slug, n: Number(n) });
  };
  return (
    <Popover isOpen={isOpen} onOpenChange={setIsOpen}>
      {children}
      <Popover.Content placement="bottom end" className="w-80 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog>
          <Popover.Heading>Compare with</Popover.Heading>
          <p className="mt-1 text-sm text-muted">Shows the two side by side in Review.</p>
          {versions.length + links.length === 0 ? (
            <p className="mt-4 text-sm text-muted">There is no other version yet.</p>
          ) : (
            <ScrollShadow size={24} className="-mx-2 mt-4 max-h-72 overflow-y-auto">
              <ListBox aria-label="Compare with" selectionMode="none" onAction={pick}>
                {versions.length > 0 && (
                  <ListBox.Section>
                    <Header>Versions</Header>
                    {versions.map((v) => (
                      <ListBox.Item key={v.number} id={`${asset.slug}@${v.number}`} textValue={`v${v.number}`}>
                        <div className="flex min-w-0 flex-col">
                          <Label elementType="span">{`v${v.number}`}</Label>
                          <Description>{versionWords(v)}</Description>
                        </div>
                        {comparing(asset.slug, v.number) && <ComparingChip />}
                      </ListBox.Item>
                    ))}
                  </ListBox.Section>
                )}
                {links.length > 0 && (
                  <ListBox.Section>
                    <Header>Linked</Header>
                    {links.map((l) => (
                      <ListBox.Item key={`${l.name}@${l.n}`} id={`${l.name}@${l.n}`} textValue={assetName(l.name)}>
                        <LinkIcon className="size-4 shrink-0 text-muted" aria-hidden />
                        <div className="flex min-w-0 flex-col">
                          <Label elementType="span" className="truncate">
                            {assetName(l.name)}
                          </Label>
                          <Description>{l.n ? `v${l.n}` : "Its newest version"}</Description>
                        </div>
                        {comparing(l.name, l.n) && <ComparingChip />}
                      </ListBox.Item>
                    ))}
                  </ListBox.Section>
                )}
              </ListBox>
            </ScrollShadow>
          )}
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}

// Above the tabs while another kind is compared with a version: which one, or why it can't be shown, with Change and
// Stop comparing. `change` is the VersionsPopover that Change opens.
// `loading` while the newest version of the linked asset `label` names is read; `how` says how Review shows the two, in
// the compare mode on screen (viewer/compare.js compareWords)
export function VsAlert({ label, error, loading = false, how, change, onLeave, onInView }) {
  const ref = useRef(null);
  useInView(ref, onInView);
  let description = error ?? how;
  if (loading) description = `Finding ${label}'s newest version.`;
  return (
    <div ref={ref} className="mt-6">
      <Alert status={error && !loading ? "danger" : "accent"} className="flex-wrap">
        <Alert.Indicator>{loading ? <Spinner color="current" size="sm" /> : error ? undefined : <CodeCompare aria-hidden />}</Alert.Indicator>
        <Alert.Content className="basis-0">
          <Alert.Title>{error && !loading ? `Can't compare with ${label}` : `Comparing with ${label}`}</Alert.Title>
          <Alert.Description>{description}</Alert.Description>
        </Alert.Content>
        <AlertActions>
          {change}
          <Button size="sm" variant="secondary" onPress={onLeave}>
            Stop comparing
          </Button>
        </AlertActions>
      </Alert>
    </div>
  );
}
