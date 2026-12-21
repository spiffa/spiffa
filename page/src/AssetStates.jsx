import { Button, buttonVariants, Skeleton } from "@heroui/react";
import { ArrowLeft, TriangleExclamation } from "@gravity-ui/icons";
import Chrome from "./Chrome.jsx";
import { StateCard } from "./ui.jsx";
import { homeUrl } from "./project.js";

// The asset page's states (ui-spec.md section 8): an asset or a version that is not there or did not load, and its
// skeletons, each block where the loaded one lands, so nothing jumps when it arrives: the whole page at the first load,
// and while another version loads only the content column and the side panel's part of the version.

export function Missing({ title, description, back, onRetry }) {
  return (
    <>
      <Chrome />
      <main className="mx-auto max-w-2xl px-4 pt-10">
        <StateCard icon={TriangleExclamation} tone="danger" title={title} titleAs="h1" description={description}>
          <div className="flex flex-wrap justify-center gap-2">
            {onRetry && (
              <Button size="sm" onPress={onRetry}>
                Try again
              </Button>
            )}
            <a className={buttonVariants({ variant: "secondary", size: "sm" })} href={back ? back.href : homeUrl()}>
              <ArrowLeft aria-hidden />
              {back ? back.label : "All assets"}
            </a>
          </div>
        </StateCard>
      </main>
    </>
  );
}

// the side panel's first label and its two-line rows: a version's files, or a code review's pull requests
export function PanelSkeleton() {
  return (
    <div className="flex flex-col gap-1" aria-hidden>
      <div className="flex h-4.5 items-center px-2">
        <Skeleton className="h-3 w-24 rounded-lg" />
      </div>
      <div className="-mx-1 flex flex-col gap-1 p-1">
        {[0, 1, 2, 3].map((i) => (
          <Skeleton key={i} className="h-11 rounded-xl" />
        ))}
      </div>
    </div>
  );
}

// the label/value pairs
export function PairsSkeleton() {
  return (
    <div className="flex flex-wrap gap-x-8 gap-y-3" aria-hidden>
      {[0, 1, 2, 3, 4].map((i) => (
        <div key={i} className="flex flex-col gap-2">
          <Skeleton className="mt-0.5 h-3 w-12 rounded-lg" />
          <Skeleton className="h-5 w-28 rounded-full" />
        </div>
      ))}
    </div>
  );
}

// the tabs' track
export const TabsSkeleton = () => <Skeleton className="mt-6 h-10 w-100 max-w-full rounded-3xl" aria-hidden />;

// The first load: the page layout, with a one-line asset name
export function LoadingPage() {
  return (
    <>
      <Chrome />
      <div className="px-4 pb-24 lg:grid lg:grid-cols-[var(--panel-w)_minmax(0,1fr)] lg:gap-8 lg:px-6">
        {/* ← Assets, the name and place, then the panel's first label and its two-line rows */}
        <aside className="hidden flex-col gap-4 pt-2 lg:flex" aria-hidden>
          <div className="flex flex-col gap-1 px-2">
            <Skeleton className="h-8 w-24 rounded-full" />
            <Skeleton className="mt-3 h-4 w-48 rounded-lg" />
            <Skeleton className="my-1 h-3 w-40 rounded-lg" />
          </div>
          <PanelSkeleton />
        </aside>
        {/* the kicker, the title, the label/value pairs, the tabs */}
        <main className="min-w-0 pt-2" aria-busy="true">
          <span role="status" className="sr-only">
            Loading the asset
          </span>
          <div className="flex flex-col gap-5">
            <div>
              <div className="flex h-6 items-center">
                <Skeleton className="h-4 w-36 rounded-lg" />
              </div>
              <Skeleton className="mt-1 h-9 w-72 max-w-full rounded-lg" />
            </div>
            <PairsSkeleton />
          </div>
          <TabsSkeleton />
        </main>
      </div>
    </>
  );
}
