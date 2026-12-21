import { Button, Chip, Description, Dropdown, Header, Label, ListBox, Select } from "@heroui/react";
import { ChevronDown } from "@gravity-ui/icons";
import { candidateName, candidatesOf, isCandidate } from "../Verdict.jsx";
import { versionWords } from "../VersionPicker.jsx";
import { levelName, named } from "./levels.js";
import { buildNote } from "./profile-choice.js";
import { assetName } from "../project.js";

// A panel's header while more than one panel shows (ui-spec.md section 18, Panels): its label Chip (A-D); the source
// Select (this asset's versions, the version on screen's candidates and its other variants, then the linked models' and
// images' versions); for a model, the Dropdown of its LOD and its look (Three.js, a profile's current build, As
// reviewed, or one of a profile's last builds, listed by its source note and written <id>:<output hash>); then a
// candidate's Pick.
//   source: {asset, version, role, profile}; asset: the asset on screen ({slug, versions}); version: the version on
//     screen ({number, files}); linked: the linked models and images, [{slug, kind, versions}]
//   levels: the panel's version's LOD levels (levels.js versionLevels: {levels, source}), null while they are not
//     known; picture: the panel shows a picture, which has no LOD or look
//   look: the look the panel draws, as the address names it (three, <id>, <id>:<build>, reviewed; null while it is not
//     known); looks: what the Dropdown offers, {profiles (the asset kind's, api.Profile), builds ({id: its last done
//     builds, newest first}), reviewed (whether As reviewed is offered)}
//   onSource(next) changes the source, onLook(word) the look; pick: the candidate's Pick (PickControl.jsx), or null;
//   note: a muted line after them, such as why the panel stays at the rest pose (animation.js), or null
const versionKey = (slug, n) => `${slug}@${n}`;
// a level key a version's levels have (the LOD Dropdown's), which another version of a model keeps
const lodRole = (role) => role === "model" || role.startsWith("lod:");

// a look's name on the Dropdown's button: "Three.js", "As reviewed", a profile's title, with a build's first characters
function lookName(word, profiles) {
  if (word === "three") return "Three.js";
  if (word === "reviewed") return "As reviewed";
  const [id, build] = word.split(":");
  const title = profiles?.find((p) => p.id === id)?.title || id;
  return build ? `${title} ${build.slice(0, 7)}` : title;
}

// one item of a list: its label, and its description under it
function Item({ id, label, description, Of = ListBox }) {
  return (
    <Of.Item id={id} textValue={label}>
      <div className="flex min-w-0 flex-col">
        <Label elementType="span" className="truncate">
          {label}
        </Label>
        {description && <Description>{description}</Description>}
      </div>
      <Of.ItemIndicator />
    </Of.Item>
  );
}

export default function PanelHeader({ label, source, asset, version, linked, levels, picture, look, looks, onSource, onLook, pick, note = null }) {
  // drafts only the one shown, as the version picker words them
  const own = asset.versions.filter((v) => !v.draft || (source.asset === asset.slug && v.number === source.version));
  // the version on screen's variants, its candidates (Verdict.jsx candidatesOf) and its others: each a source of the
  // version on screen in that role
  const variants = version.files.filter((f) => f.role.startsWith("variant:"));
  const candidates = candidatesOf(version.files);
  const others = variants.filter((f) => !isCandidate(f.role));
  const fileKey = (role) => `${versionKey(asset.slug, version.number)}#${role}`;
  const listed = [
    ...own.map((v) => versionKey(asset.slug, v.number)),
    ...variants.map((f) => fileKey(f.role)),
    ...linked.flatMap((l) => l.versions.map((v) => versionKey(l.slug, v.number))),
  ];
  const onScreen = source.asset === asset.slug && source.version === version.number;
  const selected = onScreen && variants.some((f) => f.role === source.role) ? fileKey(source.role) : versionKey(source.asset, source.version);
  const name = (slug, n) => (slug === asset.slug ? `v${n}` : `${assetName(slug)} v${n}`);
  const choose = (picked) => {
    if (picked === null || picked === selected) return;
    const [at, role] = String(picked).split("#");
    const slug = at.slice(0, at.lastIndexOf("@"));
    const n = Number(at.slice(at.lastIndexOf("@") + 1));
    // a version of an image shows its picture; a model's keeps the panel's LOD
    const kind = slug === asset.slug ? "model" : linked.find((l) => l.slug === slug)?.kind;
    // a picture's file name (compare.js parseSource) is its version's only: another version shows its role's first, in
    // the four-field form (its empty profile slot is the picture's; null, a look not read yet, stays)
    const { name: _named, ...kept } = source;
    onSource({ ...kept, profile: source.profile === "" ? "three" : source.profile, asset: slug, version: n, role: role ?? (kind === "image" ? "image" : lodRole(source.role) ? source.role : "model") });
  };
  // the levels offered: registered or detected ones by their names ("Far"), plain files by their roles, as before levels
  const choices = levels?.levels.length ? levels.levels : [{ key: source.role }];
  const nameOf = (key) => (named(levels) ? levelName(choices.find((l) => l.key === key) ?? key) : key);
  const built = (looks.profiles ?? []).filter((p) => looks.builds[p.id]?.length);
  // a section's single choice, of an item id `<kind>:<value>`
  const chosen = (then) => (keys) => {
    const [key] = [...keys];
    if (key) then(String(key).slice(String(key).indexOf(":") + 1));
  };
  const lookKey = `look:${look}`;
  // the button's words: the level, and the look once it is known ("Far · Three.js", "model · Three.js")
  const shown = [nameOf(source.role), look && lookName(look, looks.profiles)].filter(Boolean).join(" · ");
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <Chip size="sm" variant="secondary" className="shrink-0">
        <Chip.Label>{label}</Chip.Label>
      </Chip>
      <Select aria-label={`Panel ${label} source`} selectedKey={selected} onSelectionChange={choose} className="w-36 max-w-full min-w-0">
        <Select.Trigger className="h-8 min-h-0 items-center py-0">
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover className="w-72">
          <ListBox aria-label={`Panel ${label} sources`}>
            <ListBox.Section>
              <Header>Versions</Header>
              {own.map((v) => (
                <Item key={v.number} id={versionKey(asset.slug, v.number)} label={`v${v.number}`} description={versionWords(v)} />
              ))}
            </ListBox.Section>
            {candidates.length > 0 && (
              <ListBox.Section>
                <Header>Candidates</Header>
                {candidates.map((f) => (
                  <Item key={f.role} id={fileKey(f.role)} label={candidateName(f)} description={f.name} />
                ))}
              </ListBox.Section>
            )}
            {others.length > 0 && (
              <ListBox.Section>
                <Header>Variants</Header>
                {others.map((f) => (
                  <Item key={f.role} id={fileKey(f.role)} label={f.role} description={f.name} />
                ))}
              </ListBox.Section>
            )}
            {linked.length > 0 && (
              <ListBox.Section>
                <Header>Linked</Header>
                {linked.flatMap((l) =>
                  l.versions.map((v) => (
                    <Item key={versionKey(l.slug, v.number)} id={versionKey(l.slug, v.number)} label={name(l.slug, v.number)} description={versionWords(v)} />
                  )),
                )}
              </ListBox.Section>
            )}
            {/* a source the lists do not hold yet (a linked asset still being read, say) */}
            {!listed.includes(selected) && (
              <ListBox.Item id={selected} textValue={name(source.asset, source.version)}>
                {name(source.asset, source.version)}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            )}
          </ListBox>
        </Select.Popover>
      </Select>
      {!picture && (
        <Dropdown>
          <Button size="sm" variant="tertiary" aria-label={`Panel ${label} LOD and look: ${shown}`} className="min-w-0">
            <span className="truncate">{shown}</span>
            <ChevronDown aria-hidden />
          </Button>
          <Dropdown.Popover placement="bottom start" className="max-w-[calc(100vw-2rem)]">
            <Dropdown.Menu aria-label={`Panel ${label} LOD and look`}>
              <Dropdown.Section
                aria-label="LOD"
                selectionMode="single"
                selectedKeys={[`role:${source.role}`]}
                onSelectionChange={chosen((role) => onSource({ ...source, role }))}
              >
                <Header>LOD</Header>
                {choices.map((l) => (
                  <Item key={l.key} id={`role:${l.key}`} label={nameOf(l.key)} Of={Dropdown} />
                ))}
              </Dropdown.Section>
              <Dropdown.Section aria-label="Profile" selectionMode="single" selectedKeys={[lookKey]} onSelectionChange={chosen(onLook)}>
                <Header>Profile</Header>
                <Item id="look:three" label="Three.js" Of={Dropdown} />
                {(looks.profiles ?? []).map((p) => (
                  <Item key={p.id} id={`look:${p.id}`} label={p.title || p.id} Of={Dropdown} />
                ))}
                {looks.reviewed && <Item id="look:reviewed" label="As reviewed" Of={Dropdown} />}
              </Dropdown.Section>
              {built.map((p) => (
                <Dropdown.Section
                  key={p.id}
                  aria-label={`${p.title || p.id} builds`}
                  selectionMode="single"
                  selectedKeys={[lookKey]}
                  onSelectionChange={chosen(onLook)}
                >
                  <Header>{`${p.title || p.id} builds`}</Header>
                  {looks.builds[p.id].map((b) => (
                    <Item key={b.build} id={`look:${p.id}:${b.build}`} label={buildNote(b)} Of={Dropdown} />
                  ))}
                </Dropdown.Section>
              ))}
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      )}
      {pick}
      {note && <p className="text-xs text-muted">{note}</p>}
    </div>
  );
}
