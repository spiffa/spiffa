// A section's anchor from its heading, as GitHub makes it: lower case, its spaces as dashes, and no other sign
export const slugOf = (heading) =>
  heading
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .replace(/\s/g, "-");
