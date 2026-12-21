import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Chip, Dropdown, Label } from "@heroui/react";
import { ChevronDown } from "@gravity-ui/icons";
import { api, fmt, navigate } from "./api.js";
import { projectUrl, rememberHandle } from "./project.js";

// The projects the project list shows (GET /api/projects?listed=1, api.Project), the one changed last first: null
// until they come, and `reload` to read them again. A failed read keeps what was read last.
export function useProjects() {
  const [list, setList] = useState(null);
  const request = useRef(0);
  const reload = useCallback(() => {
    const n = ++request.current;
    api("GET", "/api/projects?listed=1").then(
      (next) => n === request.current && setList(next),
      () => {},
    );
  }, []);
  useEffect(reload, [reload]);
  return { list, reload };
}

// a project's name as the page shows it: the name its settings give, else its handle
export const projectName = (p) => p.name || p.handle;

// The switcher in the header (ui-spec.md section 39): the current project's name, a menu of the other projects, each
// with the threads awaiting the owner in it, and All projects. Choosing one goes there, and it becomes the project used
// last on this device.
export default function ProjectSwitcher({ handle }) {
  const { list, reload } = useProjects();
  const current = list?.find((p) => p.handle === handle);
  const others = (list ?? []).filter((p) => p.handle !== handle);
  const go = (key) => {
    if (key === "all") {
      navigate("/projects");
      return;
    }
    rememberHandle(String(key));
    navigate(projectUrl(key));
  };
  return (
    <Dropdown onOpenChange={(open) => open && reload()}>
      <Button size="sm" variant="ghost" aria-label={`Project ${current ? projectName(current) : handle}`} className="min-w-0 max-w-48 sm:max-w-72">
        <span className="truncate">{current ? projectName(current) : handle}</span>
        <ChevronDown className="shrink-0" aria-hidden />
      </Button>
      <Dropdown.Popover placement="bottom start">
        <Dropdown.Menu aria-label="Projects" onAction={go}>
          {[
            ...others.map((p) => (
              <Dropdown.Item key={p.handle} id={p.handle} textValue={projectName(p)}>
                <Label className="min-w-0 flex-1 truncate">{projectName(p)}</Label>
                <Chip size="sm" variant="soft" color={p.awaitingOwner > 0 ? "accent" : "default"} aria-label={`${fmt(p.awaitingOwner)} waiting for you`}>
                  {fmt(p.awaitingOwner)}
                </Chip>
              </Dropdown.Item>
            )),
            <Dropdown.Item key="all" id="all" textValue="All projects">
              <Label>All projects</Label>
            </Dropdown.Item>,
          ]}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}
