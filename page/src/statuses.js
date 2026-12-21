// How the asset list filters its rows by status (ui-spec.md section 38), apart from React. A row's `status` is the one
// its Status chip shows: its latest version's (the newest that is neither a draft nor withdrawn), in_review until a
// verdict, then approved, changes_requested or declined as the latest verdict says; "" when it has no such version
// (none yet, or drafts only), which shows no chip. A listed row is never superseded: its latest version is the newest.

// a version's status as its soft Chip words and colours it (the list's Status column, the asset page's heading)
export const STATUS = {
  in_review: ["In review", "accent"],
  approved: ["Approved", "success"],
  changes_requested: ["Changes requested", "warning"],
  declined: ["Declined", "danger"],
  superseded: ["Superseded", "default"],
};

// the option that lists the archived assets in place of the others
export const ARCHIVED = "archived";

// the filter's options after "All statuses", in order, each as its row's chip words it
export const STATUS_OPTIONS = [
  ...["in_review", "approved", "changes_requested", "declined"].map((id) => ({ id, label: STATUS[id][0] })),
  { id: ARCHIVED, label: "Archived" },
];

// the chosen status of an address's ?status=, "" (all) for none or one the filter does not have
export const statusParam = (value) => (STATUS_OPTIONS.some((o) => o.id === value) ? value : "");

// the option's words, "" for all
export const statusLabel = (chosen) => STATUS_OPTIONS.find((o) => o.id === chosen)?.label ?? "";

// whether a row is kept when `chosen` is the filter: the row whose chip says it; "" keeps every row, and so does
// Archived, whose rows are the archived list itself (Assets' load). A row without a chip (no version, or drafts only)
// shows under All statuses alone.
export function hasStatus(row, chosen) {
  if (!chosen || chosen === ARCHIVED) return true;
  return row.status === chosen;
}
