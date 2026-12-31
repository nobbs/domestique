# Glossary

The words this project uses, and the one meaning each of them has.

This file describes the vocabulary the code should use. Where the code
disagrees, [naming-drift.md](naming-drift.md) records the disagreement and what
the fix would be; an entry is deleted from it as the rename lands.

Definitions that carry contractual weight live in
[`docs/specs`](specs) and are linked from here rather than restated.

## The unit of the application

**route** — one ride's worth of geometry, the thing the library holds, the map
draws and a reader opens. It is identified by `provider`, `sourceRouteId` and
`stageOrder` together; no one of those is an identity on its own.

**source route** — the thing at the provider that a route was made from. A
VeloPlanner route may be divided into several ordered pieces, and each piece
becomes one route here. A Komoot tour has no such division, so it becomes
exactly one route (see [service.md](specs/service.md), "Source and course
representation").

The API type `Route` is the *piece*; the id inside it names the *whole*. The
whole is a **source route**, and the field is `sourceRouteId`.

**stage** — VeloPlanner's word for a source route's ordered pieces, and the
right word when talking about the provider or about storage. It is not the word
for the thing a reader opens; that is a route. `stageOrder` keeps its name as an
ordinal within a source route, which is a stage concept. The `:stage:` segment
of a Wahoo external ID is frozen: ownership is matched against it, and
respelling it would orphan the library.

**course** — the FIT-file rendering of a route, and only that. It belongs to the
encoder boundary and to Wahoo, never to the browser UI.

**ride** — what a person does with a route. It names the model and the reader's
own inputs (ride model, "Ride start"), never a stored entity and never a
duration: a duration is *moving time*.

**activity** — a ride a rider's device recorded and Wahoo holds, read back as a
summary and, later, its FIT record stream. It is stored against the target
whose account recorded it; Wahoo's own word for one, *workout*, stays inside
the `wahoo` adapter and never crosses into the service or the UI.

## Where routes come from and go

**provider** — the upstream service a route was read from: VeloPlanner or
Komoot, or `local` for a route this service composed itself. This is the word
on the wire (`/v1/providers/{provider}/…`) and the word in code.

**source** — the read half of synchronisation, and the settings that configure
it. "Source" is the role; "provider" is the identity. A sentence about *which*
service says provider; a sentence about *reading* says source.

**target** — a Wahoo destination that routes are written to. This is the word on
the wire, in types, and in the interface. It is not a *slot* and not, on its
own, an *account*. Belongs to exactly one subject — see *rider* — except a
target authorised before ownership existed, which belongs to none until an
admin assigns one by hand.

**slot** — a target's own identity: the value every stored authorisation,
target route, and recorded run is keyed by. For a self-service target this is
the same value as the owning subject's, not a name an operator chose (see
[configuration.md](specs/configuration.md)); a slot with no matching subject is
one authorised before ownership existed. This is configuration and storage's
word; the wire and the interface say *target*.

**account** — a set of credentials, and only that. A source has one (a library
is read with a login of its own) and a target has one (an authorised Wahoo
connection, belonging to whichever subject owns that target). "Account" alone
never identifies which side is meant: say *source account* or *target
account*, or name the side directly. The destination itself is a *target*, in
the interface as on the wire — "what the targets hold", not "what the accounts
hold".

## The library

**library** — the collection of routes this service holds. Nothing else. A
remote service is a *source* or a *provider*; MapLibre is *MapLibre*.

**atlas** — one route's own page, at `/routes/{provider}/{id}/{stage}`: the route
on a map, its panel, and the dock along the foot. The code's name for that page
(`AtlasPage`); what it draws on is a *map*. It is a browser UI word only — the
API has no atlas.

**search palette** — the one way to find a route: a panel ⌘K or the menu bar's
Search button opens on any page, narrowing the *library* by name and measure,
ranking what is left, and previewing the highlighted route on a map. An admin on
a deployment that plans also finds their drafts there. A browser UI word only;
it asks the API for nothing a route page does not, apart from the plan listing.

## Identity and the map

**route key** — the string `provider/sourceRouteId/stageOrder` that identifies
one route. Produced by `routeKey()`. Every variable holding one is a *key*, and
the qualifier says which route it is: `openKey`, `hoveredKey`, `pickedKey`.
There is no *stage key*; it is the same string.

**legend** — the colour reference for gradient bands and surface classes, which
is also the control that filters by them. The component is `RouteLegend` and its
swatch is a `LegendChip`. A legend is not a key; `routeKey()` produces the other
thing entirely.

## Reading a route

**selection** — a stretch of the route the reader has picked out, expressed as a
`DistanceWindow`. Picking a *row* in the library is not a selection; that route
is *picked*, or *open*, or *hovered*, or *focused*.

**distance window** — a start and end distance along one route. Always written
in full; `window` on its own is the browser's.

**highlight** — a gradient band or surface class held above the others. Distinct
from a selection: a highlight is a class of ground, a selection is a stretch of
one route.

**moving time** — the predicted time in motion for a route, `movingSeconds` on
the wire. `cumulativeSeconds` is the same quantity accumulated per coordinate.
There is no separate "ride time" or "elapsed time"; those are the same thing
under other names.

**ahead of prediction** — how far a ride was ahead of its route's *moving time*
at one place along the route, measured by the ride's own moving time;
`aheadOfPrediction` on the wire, shown in signed minutes. Behind is the same
figure below zero, never a word of its own.

**ascent** — total metres climbed, shown as "Ascent". Over a route it is the
positive steps of the stored profile; over a ride's own samples it is counted
with a three-metre hysteresis, which is what the rider's head unit agrees
with. Neither is the ground: both sit a few per cent under a surveyed climb.

**descent** — total metres lost over a route, `descentMetres` on the wire. The
route panel pairs it with ascent in one "Ascent" figure rather than giving it
a visible label of its own; an up/down arrow and a screen-reader-only word
tell the two apart.

**climb** — one named sustained ascent within a route, of the kind `ClimbsList`
enumerates. A route's total ascent is not a climb. The service and the
browser find them by the same rule, over the same window, at the same
gradient; a disagreement between the two is a defect.

**weather grid** — Open-Meteo's spatial forecast files, relayed by
`/v1/weather-grid/*` and read straight into the map's own wind, temperature,
rain and cloud overlays over the whole viewport. Distinct from a route's own
forecast, which is a series of point readings along one route's geometry, not
a grid over an area.

## Planning

**plan** — an ordered list of waypoints and a profile that an admin composed on
the map, owned by this service and nothing upstream. A published plan is a
route under the `local` provider; a draft is not a route at all (see
[service.md](specs/service.md), "HTTP wire contract").

**waypoint** — one point a plan's route must pass through, in the order the
admin placed it. The routing engine decides the line between two of them; a
waypoint is never itself a point of the geometry.

**straight leg** — a leg of a plan the routing engine draws as a straight line
between two waypoints instead of routing it along ways, marked on the waypoint
it arrives at.

**avoided area** — a circle on a plan the routing engine keeps its route out of.

**profile** — the routing engine's costing a plan is routed with: trekking,
fastbike, or gravel. Stored with the plan, so re-routing it keeps the choice.

**draft / published** — a plan's two states. Publishing is what makes it a
route and puts it in the inventory; unpublishing takes it out again, on the
same terms as deleting it. Either is pushed at once.

**plan push** — writing one plan, and no other route, to every connected target
the moment it is published or re-saved, or removing it when it is unpublished
or deleted: the `sync:plan` task. Not a plan's `pushing` windows, which are
where the rider walks.

**delivery** — one target's standing with one plan: `current`, `pending`,
`failed` or `absent`, as the planner reports it.

**cue** — one turn instruction on a rider's device: what to do and how far
along the route. A plan's cues are the routing engine's, carried as FIT course
points only when the plan's cue switch is on; every other route's cues are the
device's own.

## Synchronisation

**sync** — the process, spelled this way everywhere: the nav label, the route,
the Go package and the settings section. Not "synchronisation" in one place and
"sync" in another.

**run** — one recorded execution of a sync phase.

**phase** — one half of a sync: `source` (reading) or `targets` (writing).
"Half" is fine in prose; the identifier is always *phase*.

**convergence** — how far a target's held routes have caught up with the
library: `current`, `lagging`, `failed` or `unauthorized`. See
[sync-lifecycle.md](specs/sync-lifecycle.md).

## Sign-in

**subject** — the OIDC `sub` claim Auth0 asserts for a signed-in identity, such
as `github|123456`. It is the wire word and the code word alike; it is never
called a *principal*, a *user*, or an *account* — those name other things this
project already uses those words for.

**allowed subject** — a subject the tenant's post-login Action asserted the
access claim for, and therefore authorised. That decision is made once, at
sign-in, not re-checked against anything live on every later request; the
fixed session lifetime below is what bounds how long it can go stale.

**admin** — a subject the tenant's post-login Action asserted the admin claim
for. Distinct from *operator*: an admin holds cross-subject rights within the
running service, asserted the same way *allowed subject* is; an operator runs
the service and holds its configuration. The two are often the same person,
but a sentence meaning one does not mean the other.

**session** — the browser's proof of a subject's sign-in: the
`__Host-domestique_session` cookie and the `web_sessions` row its hash
identifies. Fixed at a 24-hour lifetime, not renewed on use. See
[configuration.md](specs/configuration.md#runtime-state) for what a session
shares the state database's fate with.

**API token** — a named, expiring bearer credential an admin creates so that a
program can use the API as them. Read-only unless created to make changes. It is
not a *session*: no browser holds one, and it reaches less. See
[service.md](specs/service.md#api-tokens). Unqualified, *token* also names
OAuth and Wahoo credentials, so say which.

## People

**reader** — the person using the browser UI.

**operator** — the person running the service and holding its configuration.
They are the same person here, but not the same role, and a sentence usually
means one of them.

**rider** — a signed-in subject who owns a Wahoo target, self-service created
by their own first "Connect." Every reader with an authorised Wahoo account is
a rider; not every reader has connected one yet, and an admin sees every
rider's target where a rider sees only their own.

**rider profile** — one rider's own body and equipment: maximum, resting and
threshold heart rate, functional threshold power, rider and bike mass, and the
bicycle's drag area and rolling resistance. Kept per subject, not per target,
and never another rider's. Not a *setting*: the settings are the service's and
shared, this is one person's own.

**training load** — how much one ride took out of the rider, as a single
number. This service keeps two scales side by side and converts between neither:
Banister's TRIMP, from time and heart-rate reserve, and TSS, where an hour at
threshold is a hundred — measured from power where the ride carried a meter and
from heart rate otherwise.

**fitness / fatigue / form** — the timeline every training application draws:
[[training load]] averaged exponentially over six weeks and over one, and their
difference. Fresh above zero, buried below it. Folded at read time from the
stored per-ride load, never stored itself.

**derived metrics** — what a ride's stored samples say about it: time in zones
and [[training load]], which a [[rider profile]] shapes, and the plain means its
own sensors came to, which it does not. Worked out once by `activity:derive` and
stored beside the ride, never read from a provider.

**estimated power** — power this service worked out from a ride's own track
for a bicycle carrying no meter, a force balance over grade, speed,
acceleration and mass at the rider's own drag area and rolling resistance,
reported as the mean while pedalling beside the share of the ride that was.
Always named as an estimate, never mixed with measured power, and never an
input to a [[training load]].

**estimated calories** — energy worked out from a ride's own average power,
measured where the ride carried a meter and [[estimated power]] otherwise, at
a fixed gross efficiency. Served beside a ride's own `caloriesKcal`, which a
device usually derives from heart rate, purely so a rider can compare the
two; never mixed with it, never an input to a [[training load]].

**recorded weather** — what a ride was actually ridden through, asked of the
weather provider once after the ride's samples were stored and kept per hour.
Distinct from a *forecast*, which is about a course somebody is planning to
ride: one is the past tense of the other, and the two are never mixed.

**analysis** — what a language model made of one [[activity]]: a document
naming the kind of ride, a one-paragraph plain-text summary, what it did to
[[fitness / fatigue / form]], highlights, concerns, and one recommendation for
the next session. Written by `activity:analyse`, or by `activity:reanalyse`
when an administrator asks again, from the ride's recording, its
[[derived metrics]], its weather and route, and the rider's recent rides and
load, stored beside the ride with the
model and prompt revision that produced it, and never read back into any figure
this service computes.

**suggestion** — a figure a rider's own recent rides imply for one profile
parameter, offered beside its field and stored nowhere. It is not a value until
the rider has saved it as one.

## Spelling

British spelling in prose and in identifiers this project owns:
*authorisation*, *synchronisation*, *colour*. American spelling only where it is
someone else's wire value — `authorized`, `unauthorized` and
`needs_reauthorization` arrive that way and are quoted, not translated.

The browser UI is *the browser UI* in prose, `webui` in package and path names,
and `WebUI` in exported Go and TypeScript identifiers.
