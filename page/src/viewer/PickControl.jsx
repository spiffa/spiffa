import { useState } from "react";
import { Button, Chip, Popover, TextArea, toast } from "@heroui/react";
import { postOnce } from "../api.js";
import { pending } from "../ui.jsx";
import { candidateName } from "../Verdict.jsx";

// A candidate panel's Pick (ui-spec.md section 18, Panels): a secondary Button that opens a Popover with an optional
// comment and Pick, which posts the owner's pick of the candidate as the side panel's Pick does (FilesPanel.jsx), and the
// success Chip "Picked" while it is the version's last pick. A pick is not a verdict.
//   slug: the asset on screen; version: the version on screen in full (its picks, which its live update brings);
//   file: the candidate the panel shows (Verdict.jsx candidatesOf)
export default function PickControl({ slug, version, file }) {
  const [isOpen, setIsOpen] = useState(false);
  const [comment, setComment] = useState("");
  const [sending, setSending] = useState(false);
  const name = candidateName(file);
  const pick = async () => {
    setSending(true);
    try {
      await postOnce(`/api/assets/${slug}/-/versions/${version.number}/pick`, { file: file.id, body: comment });
      setComment("");
      setIsOpen(false);
    } catch (e) {
      toast.danger("Couldn't pick", { description: e.message, timeout: 10000 });
    }
    setSending(false);
  };
  return (
    <>
      <Popover isOpen={isOpen} onOpenChange={setIsOpen}>
        <Button size="sm" variant="secondary" className="shrink-0">
          Pick
        </Button>
        <Popover.Content placement="bottom start" className="w-80 max-w-[calc(100vw-2rem)]">
          <Popover.Dialog aria-label={`Pick ${name}`}>
            <Popover.Heading>{`Pick ${name}`}</Popover.Heading>
            <TextArea
              aria-label="Comment (optional)"
              placeholder="Comment (optional)"
              rows={2}
              value={comment}
              onChange={(e) => setComment(e.target.value)}
              className="mt-3 w-full"
            />
            <div className="mt-4 flex justify-end gap-2">
              <Button size="sm" variant="tertiary" onPress={() => setIsOpen(false)}>
                Cancel
              </Button>
              <Button size="sm" isPending={sending} onPress={pick}>
                {pending("Pick")}
              </Button>
            </div>
          </Popover.Dialog>
        </Popover.Content>
      </Popover>
      {version.picks.at(-1)?.file === file.id && (
        <Chip size="sm" color="success" className="shrink-0">
          <Chip.Label>Picked</Chip.Label>
        </Chip>
      )}
    </>
  );
}
