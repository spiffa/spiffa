import { useRef, useState } from "react";
import { AlertDialog, Button, ButtonGroup, Chip, Description, Dropdown, Label, Link, Popover, Radio, RadioGroup, TextArea, TextField, toast } from "@heroui/react";
import { Archive as ArchiveIcon, Check, ChevronDown, CircleExclamation, CircleXmark } from "@gravity-ui/icons";
import { api, assetUrl, postOnce, relativeTime } from "./api.js";
import { approveNote } from "./entry.js";
import { pending } from "./ui.jsx";

// A version's candidates, a round's seeds: its files whose role is variant:a to variant:d, in that order (another
// variant, such as variant:nohat, is shown, not picked); and a candidate's name, the letter after "variant:"
export const isCandidate = (role) => /^variant:[a-d]$/.test(role);
export const candidatesOf = (files) => files.filter((f) => isCandidate(f.role)).sort((a, b) => a.role.localeCompare(b.role));
export const candidateName = (f) => f.role.slice("variant:".length).toUpperCase();

// The candidates as radios: the name, and the file's name under it
export function Candidates({ label, files, value, onChange, className }) {
  return (
    <RadioGroup aria-label={label} value={value} onChange={onChange} className={className}>
      {files.map((f) => (
        <Radio key={f.id} value={String(f.id)}>
          <Radio.Content>
            <Radio.Control>
              <Radio.Indicator />
            </Radio.Control>
            <Label>{candidateName(f)}</Label>
          </Radio.Content>
          <Description className="truncate">{f.name}</Description>
        </Radio>
      ))}
    </RadioGroup>
  );
}

const failed = (what) => (e) => toast.danger(`Couldn't ${what}`, { description: e.message, timeout: 10000 });

// An approval's write to assets.json that failed, or went to another checkout's file, as a toast (approveNote)
function noteWrite(verdict) {
  const note = approveNote(verdict?.assetsFile);
  if (note?.danger) toast.danger(note.title, { description: note.description, timeout: 10000 });
  else if (note) toast.success(note.title, { description: note.description, timeout: 10000 });
}

// The verdicts on a version that is not a draft (ui-spec.md section 13): one split button, a ButtonGroup whose main part
// shows the version's latest verdict and whose arrow, a Dropdown, offers the other verdicts. No verdict yet: the main part
// approves in one click (or asks which candidate first); Approved on success, Changes requested on warning and Declined on
// danger each open who gave it and when. Request changes and Decline open their popovers from the menu, anchored to the
// group. `version` is the version on screen in full; `approved` is the asset's approved version's number (null for none),
// which, when it is another version, a quiet link before the group names; `onShow(n)` shows version n in place. Nothing
// changes on the spot: the state and the history follow by the live update.
export default function Verdict({ slug, version, approved, onShow }) {
  const hint = approved != null && approved !== version.number && <ApprovedHint slug={slug} n={approved} onShow={onShow} />;
  const group = useRef(null);
  // which popover hangs from the group: "approve" (the candidates), "approved", "changes", "decline", or none
  const [open, setOpen] = useState(null);
  const [approving, setApproving] = useState(false);
  if (version.draft) return hint || null;
  const path = `/api/assets/${slug}/-/versions/${version.number}`;
  const candidates = candidatesOf(version.files);
  const latest = version.verdicts?.at(-1);
  const state = STATES[latest?.value] ?? STATES.none;
  const anchor = (kind) => ({ ref: group, isOpen: open === kind, onOpenChange: (o) => setOpen(o ? kind : null) });
  // Approve, from the main part or the menu: at once, or on a version with candidates by asking which one first
  const approve = async () => {
    if (candidates.length > 0) return setOpen("approve");
    setApproving(true);
    await postOnce(`${path}/verdict`, { value: "approved" }).then(noteWrite, failed("approve"));
    setApproving(false);
  };
  return (
    <>
      {hint}
      <VerdictGroup
        groupRef={group}
        state={state}
        isPending={approving}
        onMain={state.opens ? () => setOpen(state.opens) : approve}
        onAction={(key) => (key === "approve" ? approve() : setOpen(key))}
      />
      {candidates.length > 0 && <ApproveCandidate path={path} version={version} candidates={candidates} anchor={anchor("approve")} />}
      <Approved version={version} verdict={latest?.value === "approved" ? latest : null} candidates={candidates} anchor={anchor("approved")} />
      <RequestChanges path={path} verdict={latest?.value === "changes_requested" ? latest : null} anchor={anchor("changes")} />
      <Decline path={path} version={version} verdict={latest?.value === "declined" ? latest : null} anchor={anchor("decline")} />
    </>
  );
}

// The split button's states, by the version's latest verdict: the main part's words, icon and colour (`.verdict-*` in
// app.css; none is the primary button), the popover it opens (none approves), and the menu's items, the other verdicts
const ITEMS = {
  approve: { label: "Approve", icon: Check },
  changes: { label: "Request changes", icon: CircleExclamation },
  decline: { label: "Decline", icon: CircleXmark },
};
const STATES = {
  none: { label: "Approve", icon: Check, items: ["changes", "decline"] },
  approved: { label: "Approved", icon: Check, className: "verdict-approved", opens: "approved", items: ["changes", "decline"] },
  changes_requested: { label: "Changes requested", icon: CircleExclamation, className: "verdict-changes", opens: "changes", items: ["approve", "decline"] },
  declined: { label: "Declined", icon: CircleXmark, className: "verdict-declined", opens: "decline", items: ["approve", "changes"] },
};

// [ main part | ▾ ]: the main part on the state's colour, and the arrow, "More decisions", on the same, with the menu of
// the other verdicts. Disabled (`isDisabled`) while the version loads, so the actions row keeps its size.
function VerdictGroup({ groupRef, state, isPending = false, isDisabled = false, onMain, onAction }) {
  const Icon = state.icon;
  return (
    <ButtonGroup ref={groupRef} aria-label="Verdict">
      {/* size and isDisabled on each: the arrow, inside the Dropdown, is not the group's direct child */}
      <Button size="sm" className={state.className} isDisabled={isDisabled} isPending={isPending} onPress={onMain}>
        {pending(state.label, <Icon aria-hidden />)}
      </Button>
      <Dropdown>
        <Button size="sm" isIconOnly className={state.className} isDisabled={isDisabled} aria-label="More decisions">
          <ButtonGroup.Separator />
          <ChevronDown aria-hidden />
        </Button>
        <Dropdown.Popover placement="bottom end">
          <Dropdown.Menu aria-label="More decisions" onAction={onAction}>
            {state.items.map((id) => {
              const { label, icon: ItemIcon } = ITEMS[id];
              return (
                <Dropdown.Item key={id} id={id} textValue={label}>
                  <ItemIcon aria-hidden className="size-4 shrink-0 text-muted" />
                  <Label>{label}</Label>
                </Dropdown.Item>
              );
            })}
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
    </ButtonGroup>
  );
}

// "v25 is approved": a link to the asset's approved version, when the version on screen is another one
function ApprovedHint({ slug, n, onShow }) {
  const href = assetUrl(slug, n);
  return (
    <span className="inline-flex min-h-8 items-center gap-1 text-sm text-muted">
      <Check aria-hidden className="size-4 text-success" />
      <Link
        href={href}
        className="text-sm"
        onClick={(e) => {
          // a plain click shows it in place, as the version picker does; a modified one opens a tab as a link does
          if (!onShow || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          onShow(n);
        }}
      >
        {`v${n} is approved`}
      </Link>
    </span>
  );
}

// When a verdict was given: "2 hours ago", the full date and time in its title
const When = ({ iso }) => (
  <time dateTime={iso} title={new Date(iso).toLocaleString()}>
    {relativeTime(iso)}
  </time>
);

// Who approved the version and when, and the candidate picked: the Approved main part's popover. Open only while the
// version is approved, so a verdict that lands while it is open closes it.
function Approved({ version, verdict, candidates, anchor }) {
  const picked = verdict && candidates.length > 0 && candidates.find((f) => f.id === version.picks?.at(-1)?.file);
  return (
    <Popover isOpen={anchor.isOpen && Boolean(verdict)} onOpenChange={anchor.onOpenChange}>
      <Popover.Content placement="bottom end" triggerRef={anchor.ref} className="w-80 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog>
          <Popover.Heading>{`v${version.number} is approved`}</Popover.Heading>
          {verdict && (
            <p className="mt-2 text-sm">
              {`${verdict.reviewer} approved it `}
              <When iso={verdict.created} />
              {picked ? `, picking ${candidateName(picked)} (${picked.name}).` : "."}
            </p>
          )}
          <p className="mt-2 text-sm text-muted">A request for changes or a decline replaces the approval.</p>
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}

// The split button drawn disabled while the version loads, so the actions row keeps its size
export function VerdictLoading() {
  return <VerdictGroup state={STATES.none} isDisabled />;
}

// On a version with candidates, Approve asks which one first: the pick, then the approval.
function ApproveCandidate({ path, version, candidates, anchor }) {
  const [file, setFile] = useState("");
  const [sending, setSending] = useState(false);
  // it opens on the last pick, made here or elsewhere
  const [wasOpen, setWasOpen] = useState(false);
  if (anchor.isOpen !== wasOpen) {
    setWasOpen(anchor.isOpen);
    if (anchor.isOpen) setFile(String(version.picks.at(-1)?.file ?? ""));
  }
  const approve = async () => {
    setSending(true);
    try {
      // a candidate picked last already is not picked again
      if (Number(file) !== version.picks.at(-1)?.file) await postOnce(`${path}/pick`, { file: Number(file), body: "" });
      noteWrite(await postOnce(`${path}/verdict`, { value: "approved" }));
      anchor.onOpenChange(false);
    } catch (e) {
      failed("approve")(e);
    }
    setSending(false);
  };
  return (
    <Popover isOpen={anchor.isOpen} onOpenChange={anchor.onOpenChange}>
      <Popover.Content placement="bottom end" triggerRef={anchor.ref} className="w-80 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog>
          <Popover.Heading>Which one do you approve?</Popover.Heading>
          <Candidates label="Which one do you approve?" files={candidates} value={file} onChange={setFile} className="mt-3" />
          <div className="mt-4 flex justify-end gap-2">
            <Button size="sm" variant="tertiary" onPress={() => anchor.onOpenChange(false)}>
              Cancel
            </Button>
            <Button size="sm" isDisabled={!file} isPending={sending} onPress={approve}>
              {pending("Approve")}
            </Button>
          </div>
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}

// Request changes needs a summary, the verdict's body, which the agent reads. A failed send keeps it. When the version's
// latest verdict asked for changes (`verdict`), the Changes requested main part opens it, showing who asked and when,
// and the summary, above the field for another request; otherwise the menu's Request changes does.
function RequestChanges({ path, verdict, anchor }) {
  const { isOpen, onOpenChange: setIsOpen } = anchor;
  const [summary, setSummary] = useState("");
  const [sending, setSending] = useState(false);
  const send = async () => {
    if (!summary.trim() || sending) return;
    setSending(true);
    try {
      await postOnce(`${path}/verdict`, { value: "changes_requested", body: summary });
      setSummary("");
      setIsOpen(false);
    } catch (e) {
      failed("request changes")(e);
    }
    setSending(false);
  };
  return (
    <Popover isOpen={isOpen} onOpenChange={setIsOpen}>
      <Popover.Content placement="bottom end" triggerRef={anchor.ref} className="w-88 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog>
          <Popover.Heading>Request changes</Popover.Heading>
          {verdict && (
            <div className="mt-2 text-sm">
              <p>
                {`${verdict.reviewer} requested changes `}
                <When iso={verdict.created} />:
              </p>
              <p className="mt-1 max-h-32 overflow-y-auto rounded-md bg-surface-secondary px-3 py-2 whitespace-pre-wrap">{verdict.body}</p>
            </div>
          )}
          <TextField value={summary} onChange={setSummary} isRequired className="mt-3">
            <Label>Summary</Label>
            <TextArea
              autoFocus
              rows={4}
              variant="secondary"
              placeholder="What should change?"
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
                  e.preventDefault();
                  send();
                }
              }}
            />
          </TextField>
          <div className="mt-4 flex justify-end gap-2">
            <Button size="sm" variant="tertiary" onPress={() => setIsOpen(false)}>
              Cancel
            </Button>
            <Button size="sm" isDisabled={!summary.trim()} isPending={sending} onPress={send}>
              {pending("Request changes")}
            </Button>
          </div>
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}

// Decline: "no, don't use this, and don't iterate on it". The menu's Decline opens its popover, which takes an optional
// reason, the verdict's body, which the agent reads; nothing is owed back. When the version's latest verdict declined it
// (`verdict`), the Declined main part opens it, showing who declined it and when, and the reason; Approve or Request
// changes from the menu replaces it.
function Decline({ path, version, verdict, anchor }) {
  const { isOpen, onOpenChange: setIsOpen } = anchor;
  const [reason, setReason] = useState("");
  const [sending, setSending] = useState(false);
  const send = async () => {
    if (sending) return;
    setSending(true);
    try {
      await postOnce(`${path}/verdict`, { value: "declined", body: reason.trim() });
      setReason("");
      setIsOpen(false);
    } catch (e) {
      failed("decline")(e);
    }
    setSending(false);
  };
  // one Popover, held open or closed here, whether the version is declined or not, so a decline that comes while it is
  // open changes what it shows rather than leaving it open on its own
  return (
    <Popover isOpen={isOpen} onOpenChange={setIsOpen}>
      {verdict ? (
        <Popover.Content placement="bottom end" triggerRef={anchor.ref} className="w-80 max-w-[calc(100vw-2rem)]">
          <Popover.Dialog>
            <Popover.Heading>{`v${version.number} is declined`}</Popover.Heading>
            <p className="mt-2 text-sm">
              {`${verdict.reviewer} declined it `}
              <When iso={verdict.created} />
              {verdict.body ? ":" : "."}
            </p>
            {verdict.body && (
              <p className="mt-1 max-h-32 overflow-y-auto rounded-md bg-surface-secondary px-3 py-2 text-sm whitespace-pre-wrap">{verdict.body}</p>
            )}
            <p className="mt-2 text-sm text-muted">An approval or a request for changes replaces the decline.</p>
          </Popover.Dialog>
        </Popover.Content>
      ) : (
        <Popover.Content placement="bottom end" triggerRef={anchor.ref} className="w-88 max-w-[calc(100vw-2rem)]">
          <Popover.Dialog>
            <Popover.Heading>{`Decline v${version.number}`}</Popover.Heading>
            <p className="mt-2 text-sm text-muted">No, don't use it, and don't keep working on it.</p>
            <TextField value={reason} onChange={setReason} className="mt-3">
              <Label>Reason (optional)</Label>
              <TextArea
                autoFocus
                rows={3}
                variant="secondary"
                placeholder="Why not?"
                onKeyDown={(e) => {
                  if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
                    e.preventDefault();
                    send();
                  }
                }}
              />
            </TextField>
            <div className="mt-4 flex justify-end gap-2">
              <Button size="sm" variant="tertiary" onPress={() => setIsOpen(false)}>
                Cancel
              </Button>
              <Button size="sm" variant="danger" isPending={sending} onPress={send}>
                {pending("Decline")}
              </Button>
            </div>
          </Popover.Dialog>
        </Popover.Content>
      )}
    </Popover>
  );
}

// Archive, for the whole asset, after the verdicts and spaced apart from them (on a phone on a line of its own),
// quieter (ghost) so it is not hit by accident: it asks first, then archives at once (the owner's archive is immediate). An archived asset shows the
// Archived chip and Bring back in its place. The page follows by the live update.
export function ArchiveControl({ asset }) {
  const [isOpen, setIsOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const archive = async () => {
    setBusy(true);
    try {
      await api("POST", `/api/assets/${asset.slug}/-/archive`, {});
      setIsOpen(false);
    } catch (e) {
      toast.danger(`Couldn't archive ${asset.name}`, { description: e.message, timeout: 10000 });
    }
    setBusy(false);
  };
  const bringBack = async () => {
    setBusy(true);
    try {
      await api("POST", `/api/assets/${asset.slug}/-/unarchive`);
    } catch (e) {
      toast.danger(`Couldn't bring ${asset.name} back`, { description: e.message, timeout: 10000 });
    }
    setBusy(false);
  };
  // the dialog stays mounted in both states, so an archive that lands while it closes never cuts it off
  return (
    <>
      {/* apart from the verdicts: 16 px after them, and on a phone a line of its own */}
      <span className="flex w-full items-center gap-2 sm:ms-4 sm:w-auto">
        {asset.archived ? (
          <>
            <Chip size="sm">Archived</Chip>
            <Button size="sm" variant="secondary" isPending={busy} onPress={bringBack}>
              {pending("Bring back")}
            </Button>
          </>
        ) : (
          <Button size="sm" variant="ghost" onPress={() => setIsOpen(true)}>
            <ArchiveIcon aria-hidden />
            Archive
          </Button>
        )}
      </span>
      <AlertDialog.Backdrop isOpen={isOpen} onOpenChange={setIsOpen} isKeyboardDismissDisabled={false}>
        <AlertDialog.Container placement="center">
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Heading>{`Archive ${asset.name}?`}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">It leaves the asset lists; its versions and threads stay.</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                Cancel
              </Button>
              <Button isPending={busy} onPress={archive}>
                {pending("Archive")}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
