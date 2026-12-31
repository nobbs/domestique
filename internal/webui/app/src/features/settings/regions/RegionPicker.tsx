/**
 * The regions the service is limited to: switched on and off on a map, found by
 * name where the map does not show them, and listed as chips with their sizes.
 *
 * The matches are a plain list under the input rather than a popover. A popover
 * would take focus off the input on every keystroke, and the list is part of
 * the field here, not a menu over the page.
 */

import { IconSearch, IconX } from "@tabler/icons-react";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { regionBordersQuery } from "../../../api/queries";
import {
  covers,
  deselect,
  formatBytes,
  GERMAN_STATES,
  HOME_REGIONS,
  region,
  search,
  select,
} from "./model";
import { RegionMap } from "./RegionMap";
import { Size, Summary } from "./Summary";

function Chips({ value, onChange }: { value: string[]; onChange: (value: string[]) => void }) {
  return (
    <ul className="flex flex-wrap gap-2" aria-label="Selected regions">
      {value.map((slug) => {
        const chosen = region(slug);
        const name = chosen?.name ?? slug;

        return (
          <li key={slug}>
            <Badge variant="secondary" className="h-7 gap-1.5 pr-1 pl-2.5" title={slug}>
              <span>{name}</span>
              {/* Silent when unmeasured, as every other row of this card is. */}
              {chosen?.bytes === undefined || chosen.bytes === null ? null : (
                <span className="text-[var(--ink-2)]">{formatBytes(chosen.bytes)}</span>
              )}
              <button
                type="button"
                aria-label={`Remove ${name}`}
                className="grid size-5 place-items-center rounded-[9px] hover:bg-[var(--rule)]"
                onClick={() => onChange(deselect(value, slug))}
              >
                <IconX className="size-3" />
              </button>
            </Badge>
          </li>
        );
      })}
    </ul>
  );
}

/** Says that a click on a state takes away the whole of the larger region it is on through. */
function WholeHint({ value }: { value: string[] }) {
  const whole = value.find((held) => GERMAN_STATES.some((state) => covers(held, state.slug)));
  if (whole === undefined) {
    return null;
  }
  const name = region(whole)?.name ?? whole;

  return (
    <FieldDescription>
      {name} is on as a whole. Clicking one of its states switches all of {name} off.
    </FieldDescription>
  );
}

function Search({
  value,
  onChange,
  onMap,
}: {
  value: string[];
  onChange: (value: string[]) => void;
  onMap: boolean;
}) {
  const id = useId();
  const [query, setQuery] = useState("");
  // Neither what is already chosen, nor what a chosen region already contains:
  // picking a state out of a selected country would drop the country, which is
  // not what reaching for a name in a list looks like it will do.
  const matches = query.trim()
    ? search(query).filter(
        (match) => !value.includes(match.slug) && !value.some((held) => covers(held, match.slug)),
      )
    : null;

  return (
    <div className="grid gap-2">
      <FieldLabel htmlFor={id}>
        {onMap ? "Click a region on the map, or search" : "Search for a region"}
      </FieldLabel>
      {onMap ? <WholeHint value={value} /> : null}
      <div className="relative">
        <IconSearch className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-[var(--ink-2)]" />
        <Input
          id={id}
          className="pl-9"
          placeholder="Saarland, Alsace, Luxembourg…"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      </div>
      {matches === null ? null : (
        <ul
          aria-label="Matching regions"
          className="max-h-52 overflow-y-auto rounded-lg border border-[var(--rule)]"
        >
          {matches.length === 0 ? (
            <li className="px-3 py-2 text-sm text-[var(--ink-2)]">
              Nothing more is published under that name.
            </li>
          ) : (
            matches.map((match) => (
              <li key={match.slug} className="border-[var(--rule)] border-b last:border-b-0">
                <button
                  type="button"
                  className="flex w-full items-center justify-between gap-3 px-3 py-2 text-left hover:bg-[var(--base)]"
                  onClick={() => {
                    onChange(select(value, match.slug));
                    setQuery("");
                  }}
                >
                  <span className="grid">
                    <span className="text-sm">{match.name}</span>
                    <span className="font-mono text-[var(--ink-2)] text-xs">{match.slug}</span>
                  </span>
                  <Size bytes={match.bytes} />
                </button>
              </li>
            ))
          )}
        </ul>
      )}
    </div>
  );
}

export function RegionPicker({
  value,
  onChange,
}: {
  value: string[];
  onChange: (value: string[]) => void;
}) {
  const onMap = !useQuery(regionBordersQuery(HOME_REGIONS)).isLoadingError;

  return (
    <div className="grid gap-4">
      <FieldDescription>
        New routes, plans, place search and surface data stay inside these regions. Routes and plans
        you already have are kept.
      </FieldDescription>
      <div className="grid gap-5 md:grid-cols-2">
        <RegionMap value={value} onChange={onChange} />
        <div className="grid content-start gap-4">
          <Search value={value} onChange={onChange} onMap={onMap} />
          {value.length > 0 ? <Chips value={value} onChange={onChange} /> : null}
          <Summary value={value} />
        </div>
      </div>
    </div>
  );
}
