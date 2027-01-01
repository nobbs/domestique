# Domestique service specification

**Status:** accepted

This document is the normative contract for the Domestique service. Where
implementation details differ from this document, this document wins until it is
deliberately revised.

## Purpose and scope

Domestique mirrors the complete route library of one private VeloPlanner
account, and the plans an admin draws in its own planner, to two separately
authorised Wahoo accounts. It runs automatically and
uploads device-ready FIT courses directly to Wahoo; Ride with GPS is not part
of the service.

Each stage of a VeloPlanner source route is one route here, and each is a
separate Wahoo route. A source route with one stage keeps its own name. One
with several uses `Source route — Route`.

The service is a single-tenant Docker workload for an amd64 Tailnet host, which
is the only architecture the image is published for. The long-running target is a
small Linux cloud VM. It has no CLI.

The service serves a browser UI that is read-only over every route it mirrors
and lets an admin, and no one else, draw plans. Its HTTP surface is
read-only JSON for status, route data, and route geometry, except for the
protected Wahoo OAuth onboarding and disconnect flow, the manual triggers over synchronisation
and surface enrichment, the runtime settings the UI reads and writes back, and
the plans an admin composes in the browser, which are the one kind of route
this service itself owns.
The UI is a view onto stored state: it draws the whole stored library on one map,
opens any one route over that same map, and reports synchronisation on a second
view. A route is not a page of its own — it takes over the panel the search
occupies and adds its own layers to the map already on screen. The route being
read is carried in the address, and the view is linkable.

## HTTP wire contract

[`api/openapi.yaml`](../../api/openapi.yaml) is the normative API contract for
the browser API, OAuth flow, and loopback probes: JSON properties, response
codes, media types, headers, redirects, and the session, API token and Origin
requirements.
The browser document, static assets, and client-side navigation are application
routes, not API operations. The prose specifications retain lifecycle, safety,
and operating rules; they do not define a competing JSON shape.

All Domestique JSON is camelCase, apart from the standard Web Manifest's
specified property names. The one geometry response is a GeoJSON Feature served
as `application/geo+json`; its stored coordinates and surface ranges pass
through without decoding and re-encoding. Deploying this wire change requires a
browser hard reload. There is no compatibility endpoint or public SDK.

The contract is enforced at runtime rather than only described. Every request is
held to the document before it reaches a handler: the parameter bounds, the
request bodies, and the provenance requirement that marks an operation as
state-changing. A request the document does not describe is refused with the
shared error shape.

Two checks sit outside that validation and in front of it. The Access identity
is proven before the validator resolves a route: a caller that has proven
nothing is answered 401, never "no such route". The request body is capped
before the validator reads it.

Every `type: number` in the contract is IEEE 754 double precision, declared as
`format: double`. Identifiers and counts are `type: integer` and stay integral;
a route identifier is an int64. An activity id is `type: string` instead,
since a Zwift id exceeds the 2^53 range a JSON number survives exactly once a
browser parses it. Every timestamp is RFC 3339 in UTC, at second resolution.

Where a route's surface classification has been cached, the view draws it: the
route is banded by ground class on the map, and the route's split is summarised
beside its stored facts. A route with no cached classification is drawn plainly
and said to be unclassified, never presented as unsurveyed ground.

The view marks both terminals of a route and the direction of travel. The start
and the finish are marked distinctly and stay distinguishable on a route that
finishes where it started; the two markers are separated on screen rather than
drawn on one point. Direction cues are placed along the route at a spacing
measured on screen, so a route gets the same restrained handful of them whatever
its length and however far the camera is pulled back. Every cue is derived from
the stored geometry already drawn, and no request is made to answer it. Every
cue has a textual equivalent stating which way the ride leaves, whether it
returns to its start, and which way it comes back.

A surface class or a gradient band can be selected from the key. The stretches
of route it covers stay lit on the map and in the elevation chart while the rest
of the ride is dimmed. One class at a time; selecting it again restores the whole
route. This changes what is emphasised, never what is stored.

A stretch of the ride is asked for the same way on either instrument: a drag
across the elevation chart, or a drag along the painted route, selects the
distance range it covers, and both views then show that stretch until the whole
route is asked for again. A drag that begins away from the route moves the map
instead, and moving the map selects nothing. Selecting a stretch by keyboard
belongs to the elevation chart alone. This too changes what is shown, never what
is stored.

The map holds its own gestures throughout: the wheel zooms, fingers pan and
zoom, and the arrow keys answer. Nothing is printed over the cartography to ask
for them. A drag that begins on the painted route picks a stretch of the ride
instead of moving the camera.

In the atlas, the elevation chart floats across the foot of the map rather than
sitting in a column beside it, and it can be folded away to a pill that still
states the route's total climbing and the heights it runs between. The planner
instead stands its controls in a column beside the map and its chart in a strip
beneath it, which folds to a bar carrying the distance and climbing. Either
choice lasts as long as the tab and is not stored.

The UI carries one outbound link, to this service's public source repository. It
is the only navigation that leaves the authenticated origin, it opens in a new
context without a referrer, and it sends nothing: no route, geometry, or
origin address accompanies it.

No upstream route is ever edited. The UI may let an admin copy a VeloPlanner or
Komoot route into an unsaved local plan, but presents no action that writes back
to either provider. Any change to that boundary requires revising this document first.

The one provider this service may write is its own. A **plan** is an ordered
list of waypoints and a routing profile that an admin composes on the map; the
service hands the waypoints to a routing engine, self-hosted or the project's
public instance, which snaps them to
a bike-preferring road network, and the geometry that comes back is the plan's
route. Only an admin session may create, replace or delete a plan, over the
`/v1/plans` endpoints below; every other session sees a plan's route exactly as
it sees any other. The browser previews a plan while it is being drawn, but the
service routes the waypoints itself before anything is stored, and the preview
runs the same normalisation and measurement a save does over the same routing
data, so the two agree; a save answers with what it stored, and the editor
shows that answer, so the one case where the routing data changed between the
two — a weekly segment refresh landing in between — is visible rather than
silent. A plan is a **draft** until it is
published, and only a published plan is a route: a draft is visible through
the admin-only plan endpoints and nowhere else, is never in the inventory, and
never reaches a target. Publishing and unpublishing are the admin's deliberate
acts, and each is pushed at once: a replace or delete asks for that one plan to
be written to, or removed from, every connected target, whether or not the
scheduled synchronisation is switched on, and touches no other route. The
[sync lifecycle](sync-lifecycle.md) states the push's terms, deletion gates
included; the next synchronisation mirrors the same state, so the two agree.

## Constraints and non-goals

- Sync every route of every configured source, published plans included; there
  is no selection by tag, prefix, or allow-list.
- Preserve no integration with Ride with GPS.
- Do not edit an upstream route, and do not provide a command-line interface.
  The browser UI is read-only over every upstream provider; the local
  provider, which this service owns, is the one exception, on the terms above.
- Do not run a secret manager or reference a specific secret provider from Go.
- Do not back up the persistent service data. Recovery must be safe despite
  that intentional constraint.
- Do not include credentials, OAuth tokens, personal route fixtures, or the
  Wahoo client secret in this public repository.

## Deployment and access model

Docker publishes the service port only to the host's `127.0.0.1`; the
container has no public host port. A TLS-terminating reverse proxy — Traefik in
the same compose project is the documented example — is what makes the service
reachable at all: it terminates TLS, forwards the served listener alone, must
never forward the readiness listener, and must never add or trust an identity
header of its own. How it reaches that listener is the deployment's business,
over a private container network or the loopback publish; what the contract
fixes is that nothing but the proxy's own port is reachable from outside.
The service is therefore publicly reachable, and `GET /healthz` along with it;
[the Auth0 guide](../auth0.md) covers the proxy in full.

All service endpoints require a session, or on the `/v1/` API an
[API token](#api-tokens), apart from the unauthenticated surface below and the
readiness probe on its own loopback listener, which is reachable from host-local
health checking alone.

The unauthenticated surface is exactly `GET /healthz`, `GET /auth/login` — the
application entry document, offering a sign-in and writing nothing — `POST
/auth/start`, `GET /auth/callback`, `POST /auth/logout`, the two
impersonation routes below, which check a session themselves, and the build
artefacts that document loads: the hashed assets under `/assets/`, the
favicon, the two installed-copy icons, and the manifest. Those artefacts are
compiled output holding no state and no route data, and the sign-in page
cannot render without them.

The map's worker is the one build artefact **not** on that surface. It is
emitted under `/worker/` rather than `/assets/` and requires a session like
anything else. A worker takes its Content-Security-Policy from its own response
rather than from the document that started it, so a worker served to
unauthenticated callers is handed the policy those get — one naming no tile
origin — and every tile fetch it makes is refused, because the map loads its
tiles inside it. The sign-in page never asks for it: no map exists until a
session does. `GET /healthz` reads nothing and
answers static fields; the proxy example refuses it with `404`, but the
service is correct whether or not the proxy does. Everything else requires a
session: a page request without one is redirected to `/auth/login`, and an
API request without one answers JSON `401`. A session that could not be checked,
because the state database did not answer, is neither: the request is answered
`503` and the session cookie is left as it was.

Every subject Auth0 lets sign in shares the route library and its
synchronisation: what the source read holds and what it writes to Wahoo are
the same for everyone signed in. Wahoo targets are not shared the same way — a
non-admin subject sees and controls only their own target, created by their
own "Connect," while an admin subject sees and controls every target that
exists. That split is a separate namespaced claim the same Action asserts (see
below), not a second sign-in decision; every admitted subject proves
membership the same one way: a session this service itself issued.

The same claim also decides who administers the service. The shared settings,
the background activities and their schedules, the per-route reprocess request
and the per-ride re-analysis request belong to an admin subject: the endpoints marked admin-only below
answer `403` in the shared error shape to any other session, and the two
admin browser routes answer not found. The rider profile is the one settings
section outside that split, because it is one rider's own rather than the
service's: every session reads and writes it over its own subject, and the
administrator claim widens nothing about it. The only things a non-admin may
start are `sync:target`, `activity:poll`, `zwift:poll` and `mywhoosh:poll`, each over their own subject. Those rights
come from the namespaced claim the Action asserts and from nothing else — no
header, no local list, and no second gate.

A session is created only by an authorisation-code flow with PKCE (S256) and a
nonce, run against the configured Auth0 tenant through its own SDK. The
service validates the ID token Auth0 returns itself — signature (RS256),
issuer, audience equal to the configured client ID, expiry, and nonce — and
then reads one namespaced claim the tenant's post-login Action asserts: whether
this subject may hold a session at all. Who that Action admits, and on what
terms, is the tenant's own configuration, not something this file holds; a
subject the Action does not admit is refused before Auth0 ever issues a code,
answering the callback with `error=access_denied` instead.

Whether a subject may still sign in is decided at sign-in time, not re-checked
against anything live on every later request, so the session itself has to
bound how long a revoked subject's access can keep working: the gate is a
session cookie, `__Host-domestique_session`, carrying an opaque 256-bit token;
only its SHA-256 is stored, in `web_sessions`. It is `Secure`, `HttpOnly`,
`SameSite=Lax`, scoped to `Path=/` with no `Domain`, and fixed at a 24-hour
expiry — not renewed on use, so a subject is forced back through a real Auth0
round-trip within a day of any change to the Action's own decision. Signing
out revokes it server-side. Sessions live in the state database and share its
fate: a lost database signs every subject out, which is a sign-in problem
rather than a recovery one.

An admin may impersonate a rider: `POST /auth/impersonate` with a form field
`subject` naming a target owner other than itself swaps its session cookie for
a new non-admin session held by that subject, and keeps its own token aside in
`__Host-domestique_impersonator`. The impersonated session lasts one hour, not
24: the rider's own sign-in claim is never re-checked, only the admin's was.
`POST /auth/impersonate/stop` revokes the impersonated session and restores
the kept token only while it still verifies as admin; otherwise the caller is
left signed out. A kept token that could not be checked changes nothing and
answers `503`. Signing out while impersonating revokes both sessions, and
completing a sign-in revokes and clears any kept token.

No identity header — `Cf-Access-Jwt-Assertion`,
`Cf-Access-Authenticated-User-Email`, or `Tailscale-User-Login` — is ever read.

### API tokens

An admin may create API tokens, so that a program can use the `/v1/` API as
that admin without a browser sign-in. A request presents one as
`Authorization: Bearer`, and is then judged by the token alone: a session
cookie beside it is not read. A token needs no `Origin`, because a browser
never attaches one by itself.

A token is an opaque 256-bit value behind a `domestique_` prefix. Only its
SHA-256 is stored, in `api_tokens`, and the value appears in the answer that
created it and nowhere else. Its creator names it and chooses two things:

- **how long it lasts**: from one day to 90, or, chosen explicitly, until it is
  revoked. A create that names no lifetime is refused. A token carries the
  admin claim its creator held, which is only ever read at sign-in, so this is
  the one credential that outlives the session's 24-hour bound on a withdrawn
  claim. Withdrawing an admin's claim in the tenant does not end their tokens:
  another admin revokes those, or they expire if they were given an expiry.
- **whether it may change anything**. A token that may not is refused every
  method but `GET` and `HEAD`, before the contract is consulted.

What a token may do beyond that is the contract's to say, per operation: one
that does not list the `apiToken` scheme refuses every token with `403`, reads
included, so a new operation is closed until it is opened deliberately. No
token of either kind may:

- list, create or revoke tokens. The router refuses this itself as well, so
  that no contract edit alone lets a token replace itself;
- sign in, impersonate a rider, or reach anything outside `/v1/`, the Wahoo
  authorisation flow and the browser documents included;
- start `sync:clear`, the one deletion the per-target limit does not bound. The
  contract cannot tell one task from another, so the task endpoint refuses it;
- write a stored credential, disconnect a Wahoo account, or write a settings
  section that carries a credential: the Wahoo application, a source, and the
  notifications. Those sections also name the host their credential is sent
  to, so writing one could hand the credential to another host.

A token that may change things can do the rest of what its admin can: start
every other task and set schedules, write plans, reprocess and re-analyse, and write
the remaining settings, the empty-source acknowledgement among them. A
read-only token still reads everything its admin can, geometry and recorded
rides included.

Every admin sees and may revoke every token. Revoking takes effect on the next
request. An unknown, revoked or expired token is answered the same `401`; one
that could not be checked is answered `503`. Creating, revoking and every
request a token makes is logged under the token's id, with the method, the
shortened path and the status, and never its value or its name.

### Browser origin

Every state-changing endpoint additionally requires, of a browser session, an
`Origin` header exactly equal to the origin the browser UI is served from — `http.browser_origin_url`,
which is by declaration the hostname a browser reaches this service at, and from
which the Wahoo callback and the Auth0 callback are both derived. A missing,
malformed, `null`, or cross-site origin is refused with 403 before any trigger
runs or any state is written. A browser attaches `Origin` to every request
whose method is not GET or HEAD, including a same-origin one. This is a
security requirement, not an implementation detail. Sign-in start
(`POST /auth/start`) and sign-out (`POST /auth/logout`) join the
state-changing surface on those terms.

The Wahoo OAuth callback and `GET /auth/callback` are the two documented
exceptions to that rule. Both are a cross-site GET the browser is redirected
into rather than a request the page itself issues, and each carries its own
one-time, expiring, identity-bound state instead: the Auth0 callback's state
must also be presented back in a `__Host-domestique_login` cookie the same
browser was given when it started. Most refusals never reach this service at
all — the Action denies them before Auth0 issues a code, and the callback
answers `error=access_denied`. A subject that does complete the exchange
without the access claim — the Action disabled or misconfigured, say — is
shown their own `sub` on the resulting 403 page instead, the one place this
service will ever display a subject value; it is never written to a log,
which carries a stable category only.

The map view is one documented exception to the otherwise session-gated
posture.
The operator's **browser** fetches basemap tiles from a configured third-party
tile origin, and the area those tiles cover is the viewport on screen: a viewed
route's, or, once the reader presses the map's locate button, an area centred on
their own live position. The service itself never contacts a tile origin. The
raw coordinates the browser's Geolocation API returns — read when the locate
button is pressed, and once the search palette is asked to rank routes by how far
each starts from the reader — stay in the page: they move the camera or are
compared against route starts there, and are never sent to this service, a
log, storage, or the tile origin as a discrete value. Only the resulting tile
requests, naming the area rather than a point, reach it. The default is a single
keyless provider, so no credential is exposed to the browser and the requests
carry no account identity. The basemaps are a runtime setting, so an origin can
be changed, or pointed at a self-hosted tile source, without a code change.

An operator may configure more than one basemap so the reader can switch between
them. A Content-Security-Policy restricts the browser to the service's own
origin, the origin of each configured basemap, and the hosts those basemaps'
style documents name for their glyphs, sprites, and tiles — a provider is free
to split those across hosts, and a policy naming only the configured origin
leaves the reader a map with no labels or no streets. Those hosts are in the
document rather than in the settings, so the service reads each configured style
to learn them, and the TileJSON a source points at when it names one that way.
Those two document reads are the whole of what it asks a tile origin for on its
own behalf: no tile, glyph, or sprite is ever fetched by the service, and the
requests carry nothing about any route or any reader. The policy names
which origins the page *may* reach; only the basemap on screen is ever
requested. It reaches the map's worker as well as the document, which is why
that worker is served from behind the session gate rather than as a public
build artefact. A second style may be configured for a dark system colour scheme, and
must be on **its own basemap's** origin.

The map's own weather overlays — wind, temperature, rain, cloud — are the one
exception to "only what the operator configured names an origin," and are not an
exception to "the browser never reaches a third party directly." Their data is
Open-Meteo's spatial forecast files, relayed byte-for-byte through this
service's own `/v1/weather-grid/*` routes rather than fetched by the browser
from Open-Meteo's bucket. The files hold DWD's ICON-D2 on the model's own
triangular grid; a table in the page's own bundle names the nearest cell for
each point of the regular grid the overlays draw, and a file with another number
of cells is refused rather than drawn in the wrong place. The browser's own
reader still decodes those bytes with a WebAssembly module, so the policy grants
`'wasm-unsafe-eval'` — fixed, not following an operator's configuration, because
it names no origin at all, only what the page's own bundle may run. The manifest
those routes relay may be answered from a copy fetched within the last minute,
shared across every rider.

The reader's pick is remembered in the browser's own storage, under one key
holding the chosen basemap's name and nothing else. It is never sent anywhere:
the service is not told which basemap a browser loads, and the choice is kept
out of the address, so a shared link to a route does not carry it. A browser that
refuses storage still switches; it starts again from the first entry on the next
visit.

Surface classification introduces **no** such exception. The service reads a
surface index it builds itself from OpenStreetMap regional extracts, and the
whole classification happens on the host with no request leaving it. The index
also holds each way's name, or a classified road's number where it has none,
and a saved plan's turns are named from it on the same terms. No route
shape is ever sent anywhere. The only outbound traffic is the scheduled rebuild:
on its own cadence the service downloads the configured regions' published
extracts from the extract host, which learns which regions this deployment is
interested in and nothing about any route. An operator who configures no region
downloads nothing and leaves routes unclassified.

Each route is classified once per geometry per index build. The answer is cached
against both the route's content hash and the generation of the index it was
read from. A route is reclassified when its shape changes and when the map
underneath it is rebuilt, and at no other time.

Open-Meteo is the second service the deployment itself reaches outbound, after
the OpenStreetMap extract download above. The service asks Open-Meteo for an
hourly forecast at the coordinates and times `GET /v1/weather` was given. A
viewed route's shape and timing are what leaves; the request carries no identity.

The tile origin is the third, and the narrowest: the service reads the
configured style documents, and the TileJSON any of their sources points at, so
the policy can admit the hosts they name. It reads nothing else there, and a
style names a bounded number of both. Every tile, glyph, and sprite is still
fetched by the operator's **browser** alone; which area a reader is looking at
never reaches the tile origin from this service.

Every credit this service owes is shown in one place, the settings page, and
nowhere else in the UI: no credit is drawn over the map or beside the forecast.

The derived OpenStreetMap database the surface classification is built from
requires ODbL attribution, and Open-Meteo's forecasts require attribution under
its [CC BY 4.0 licence](https://open-meteo.com/en/licence). Both are constants
this service states itself, and both are always shown.

Each configured basemap requires whatever credit its own style document
declares, and that credit is read from the provider rather than held here, so it
is shown when the style can be read. A style this service cannot reach or parse
leaves the map uncredited, and costs no other credit on the page.

The Wahoo OAuth redirect URI is the HTTPS URL a browser returns to, the public
hostname plus `/oauth/wahoo/callback`:

```text
https://<hostname>/oauth/wahoo/callback
```

It must exactly match the URI registered with Wahoo and configured in the
service. The authorisation redirect is followed by the user's browser; Wahoo
does not need a public connection to the host. The Auth0 callback is derived
from the same origin the same way, as `/auth/callback`, and must be registered
with Auth0 exactly.

The state-changing HTTP surface is sign-in, sign-out, the Wahoo OAuth flow, and
the Wahoo webhook receiver, plus the task triggers, settings writes and plan
operations the sections below name:

- `POST /auth/start` begins a sign-in against the configured Auth0 tenant. It
  answers `200` with an empty body and a `Refresh` header rather than a
  redirect: a browser holds every redirect a form submission follows to the
  page's `form-action`, and a sign-in passes through the tenant and its
  identity provider. The sign-in page's policy therefore names `'self'` alone.
  Nothing begins a sign-in on its own: a signed-out, expired or refused browser
  stays on `/auth/login` until its reader presses the button.
- `GET /auth/callback` validates the returned authorisation code and issues a
  session, on the terms described above.
- `POST /auth/logout` revokes the caller's session and always answers `204`.
- `POST /auth/impersonate` and `POST /auth/impersonate/stop` start and end an
  admin's impersonation of a rider, on the terms described above.
- `POST /v1/tokens` and `DELETE /v1/tokens/{tokenId}` create and revoke an
  [API token](#api-tokens), for an admin's browser session only.
- `GET /oauth/wahoo/start` starts authorisation for the caller's own target,
  creating it on first use. The browser is never told its own subject, so this
  bare path is the only way a caller with no target yet can start one at all.
- `GET /oauth/wahoo/start/{target}` starts authorisation for a named target: a
  non-admin may only name their own subject, which the bare path above already
  covers; an admin may name any target that already exists. Either way a name
  this rule refuses is answered not found, so a non-admin cannot learn which
  other targets exist.
- `GET /oauth/wahoo/callback` validates a one-time, expiring OAuth state and
  stores the resulting refresh token.
- `DELETE /v1/settings/rider/connections/wahoo` disconnects the caller's own
  target: it asks Wahoo to withdraw the application's grant on that account,
  then forgets the Wahoo user and refresh token, leaving the target as it was
  before its first authorisation. A grant Wahoo already refuses is only
  forgotten; one Wahoo cannot be asked to withdraw stays connected and is
  answered `502`. Routes already written to the account stay there.

- `POST /webhooks/wahoo` receives Wahoo's workout notifications. It is the one
  inbound request answered outside the identity gate besides sign-in and the
  build artefacts the sign-in page loads: Wahoo holds no session, and the
  webhook is registered per application, so one URL and one shared token serve
  every connected rider.

The receiver is not under `/v1/`, is not described by the API contract, and
takes `POST` alone; any other method is the unmatched-path answer, and so is
every request until a webhook token is stored, since a receiver with nothing
to verify against would only invite guesses. Its body is
JSON, bounded like every other, and a body that does not parse is refused with
the shared error shape. The body's `webhook_token` is compared against the
stored token in constant time; a missing or wrong one is answered `401` with no
body, and the presented value is never logged. An event kind this service does
not act on is answered `200` and ignored, because Wahoo is free to add them.

A `workout_summary` is routed on the payload's `user.id` to the target whose
Wahoo user it is, and hands off that rider and the workout id nested in the
payload's summary to `activity:record`. That task reads the workout and, unless
the workout's own entry carried one, its summary from Wahoo — at most two
requests, against the whole account a poll would re-list — applies the same
recordability rule the poll does, stores it, then downloads its FIT file and
fills its samples. A notification naming no workout is answered `200` and
ignored, as is a user this deployment does not know: the unknown user is
answered exactly like one it does, so a per-application webhook cannot be used
to probe which riders are connected, and neither the user nor the presented
token reaches a log. The answer does not wait for the task, and is `200`
whether or not it was accepted — a start held by other activity work waits for
it, and only a record of that very workout already under way refuses one. **Nothing from the payload is stored.** The
notification is a hint: a workout the account does not hold, one that is not
cycling, and one already recorded each change nothing, and the schedule remains
the fallback for every notification that never arrives.

The Wahoo pair is limited to a session belonging to an allowed subject. The
state binds the calling identity and target and prevents cross-account or CSRF
callbacks. The service rejects an attempt to authorise the same Wahoo account
for two targets. The Wahoo callback joins the Auth0 callback as the surface's
other documented exception to the `Origin` rule, for the same reason: both are
a cross-site GET the browser is redirected into.

Alongside it are the operator controls over the background activities: starting
one by name, the per-task switches that decide what a schedule is allowed to
start, the per-route reprocess request, and the per-ride re-analysis request. They change what the service does
next; they change nothing it has stored about routes. A triggered run is the
same run through the same gates as a scheduled one, and an enrichment pass
asked for by name is narrower still: it never reads VeloPlanner or writes a
Wahoo target, only reworking what is already stored. Every one of them is
limited to a session belonging to an allowed subject, as the rest of the
surface is.

Beside those is the one write that changes what the service *is* rather than
what it does next: the settings write stores the runtime settings an operator
edits from the UI, defined in
[the configuration specification](configuration.md#runtime-settings). It reaches
no route, and what it writes is validated by the same rules that would have been
applied to it at startup. It is also the only endpoint that accepts a credential,
and it is write-only in both directions of that word: a submitted credential is
stored encrypted and is never read back out, by this endpoint or any other.

A synchronisation has two halves, and each is separately switched, triggered,
and reported:

- The **source** half reads every configured library and the published plans,
  validates them, and stores them. It contacts no target and needs no
  authorisation.
- The **target** half reconciles what is stored onto each Wahoo target. It reads
  the stored library rather than fetching a fresh one, so a target that was
  unreachable catches up from the last inventory known to be whole.

The switches govern the timer only. A manual trigger runs its half whether or
not the timer is allowed to. Neither switch stops a run already in flight.

The read-only JSON surface is small:

- `GET /healthz` reports local process health, on the served listener, to any
  caller including one off the reverse proxy — it reads nothing and returns
  static fields.
- `GET /readyz`, on the readiness listener alone, reports whether local
  configuration and the state the process needs are usable. It verifies nothing
  else: no VeloPlanner, Wahoo, Pushover, Auth0, or tile provider
  call, and no judgement about whether a target has completed its one-time
  authorisation. It reports a fixed category when it is not ready, never a path,
  key, or upstream detail.
- `GET /v1/status` reports current configuration readiness, last sync outcome,
  aggregate counts, target authorisation state, the
  last run of each half, and how much of the library carries a current surface
  classification together with which map build it was read from. It also reports
  whether every stored route at its current revision, except those of a library
  kept off Wahoo, has reached every configured target: one convergence word, safe aggregate current, pending and withheld counts, and
  the last reconciliation result per target, plus one overall answer that is true
  only when every target is current. A non-admin subject's answer names only
  their own target — zero or one, never another's — and the overall answer is
  computed over that same, scoped set; an admin's names every target that
  exists, each carrying who owns it, and marks the one owned by the calling
  admin's own subject so the browser can tell it apart without being told its
  own identity. Those are derived from stored revisions
  alone, never by asking Wahoo what it holds, and they describe the Wahoo
  accounts rather than what any physical head unit has downloaded. It also names
  the build that is running: the full public source commit the binary was
  compiled from, and the digest of the image carrying it when the host told the
  service one. That group is absent for a build that carries no injected
  revision. Only a full commit object name and a bare `sha256:` digest are
  served; a value that is neither is dropped rather than published. No registry,
  repository, host, tag, or path is included.
- `GET /v1/sync/runs` returns a bounded, paginated history of terminal runs,
  newest first: each one's opaque reference, half, completion time, result, safe
  failure category, and aggregate counts. Older runs are pruned as new ones are
  recorded, so it is recent history rather than a permanent record. It is the one
  read that takes query parameters: a bounded page size, and the cursor the
  previous page ended with.
- `GET /v1/routes` lists every stored route with its source route and titles,
  aggregate geometry facts, and — when the ride model has predicted this exact
  geometry with the coefficient pair in force — a predicted moving time.
  It is omitted, never zero, for a route nothing has predicted yet.
- `GET /v1/activities` returns one target's recorded activities, newest first:
  each one's workout id, start time, distance, moving and elapsed time, ascent,
  Wahoo's workout type and location ids, whether that type makes it an
  [indoor ride](#recorded-activities) ridden over no ground, and which upstream — `wahoo`,
  `zwift` or `mywhoosh` — this service read it from, never the verbatim summary document. A
  Zwift ride also carries the name Zwift lists it under — a structured
  workout's name, or a free ride's route — with Zwift's stable hash of it and
  how much of it was completed, 0 to 1, which only a workout can fall short
  of; all three are absent for every other provider. The optional `from` and
  `to` bound the start time as a
  half-open window with no default lower bound and no maximum span — `to`
  defaults to now, and `from` after `to` is refused; at most 5000 activities
  are served in one response. A caller reads
  the target they own, or the one `target` names when they are an admin;
  naming another's is `404` rather than `403`, and a caller who has no target
  yet reads an empty list.
- `GET /v1/activities/fitness` returns the rider's fitness, fatigue and form over
  time: one row per day, on both of the scales a ride's load is measured on.
  Fitness is an exponential moving average of daily load over six weeks, fatigue
  the same over one, and form their difference — fresh above zero, buried below
  it. A day nobody rode carries no load and still decays both, which is what
  makes rest visible.

  Which stress score a day carries follows the meter: the one measured from
  power where the ride recorded it, and the one measured from heart rate where
  it did not, so a rider's series stays continuous across the day a power meter
  arrives rather than stepping. An estimate worked out from the track is never
  either of them.

  It is scoped exactly as the activity list is, over the same `target`
  parameter, and takes the same `from` and `to`. The window cuts what is
  returned and never what is folded: the fold always begins at the rider's first
  ride, so a window opening years into a history opens at the fitness that
  history had built rather than at nothing. Beside the days, the time each week
  held in each heart-rate zone. A rider with no derived metrics, and one with no
  target at all, is answered with an empty series rather than an error.

  Beside the window's own power-duration curve, `powerCurvePrevious` carries
  the same curve over the equal-length window that ends where this one
  begins, so a reader can tell whether the window's best efforts moved; it is
  absent where the request named no start, and where no ride in that earlier
  window carried a meter.

  `outlook` is where the last day served leaves the rider, on each of the two
  scales: how fast fitness is moving, the daily load that has become
  habitual, the week's load that would keep it rising, and three weeks
  projected from there under three plans — rest, habitual, and a fifth more
  than habitual — each projected with an even daily load. It is absent where no
  day is served, which leaves nothing to project from. See
  [measurement.md](measurement.md) §Training load.

  Nothing about it is stored. It is a fold over the derived metrics at read
  time, which at the row counts one rider produces is cheaper than a table that
  would have to be kept true.
- `GET /v1/activities/{activityId}/track` returns one activity's recorded track
  as a GeoJSON Feature: the positioned samples as a line, the box around them,
  and the altitude at each coordinate indexed 1:1 with them, `null` where that
  sample recorded none. The altitudes are omitted entirely, never all null, when
  no positioned sample recorded one.

  Beside them, one row per step of the ride, what it was actually ridden
  through: temperature, apparent temperature, precipitation, wind speed and
  direction, cloud cover and a weather code. Each row says how long its step
  covers, so a reader can tell a quarter hour from an hour rather than inferring
  it from the spacing: a ride of the last day or two is answered by the forecast
  provider every quarter hour, anything older by hourly reanalysis, and a ride
  keeps the step it was first given. The probability of precipitation is among
  them only for the recent ride the forecast provider answers for; the
  reanalysis records what fell rather than what might have and carries no such
  figure. A step the provider held no reading for is left out entirely rather
  than carried as a row of zeroes, so every step served was measured. The whole
  array is absent both for a ride nobody has asked about and for one that was
  asked about and had nothing to answer — a ride with no usable track, or a
  place and time the provider holds no data for. Absence is therefore "there is
  no weather to show", never "it has not been read yet".

  Beside them, and only where one was worked out, the **estimated** power at
  each coordinate, indexed the same way and named `estimatedPowerWatts` rather
  than any name a measurement could carry. It is worked out at the rider's own
  drag area and rolling resistance where both are entered, and at a road
  bicycle's otherwise — only the two masses gate whether an estimate exists at
  all. It is omitted entirely for a ride that measured its own power, one with
  no usable track, and one whose rider has not entered both their own mass and
  their bicycle's mass. The estimate is never served as though it were a
  reading.

  Beside them, for every ride served a line, `availableSeries` **names** the
  series the series endpoint below would answer for it, so the page offers
  those alone rather than learning of an absence by asking. It is empty for a
  ride with none, and a prediction that could not be read is named rather than
  passed off as absent. No reading is carried with a name: nothing else the
  samples hold is served here.

  The track is scoped exactly as the list above is. An activity
  with fewer than two positioned samples is served as an unlocated Feature — a
  null `geometry`
  and no box — whose `properties.state` says why: `pending` for samples not
  downloaded yet, `empty` for samples too few of which carried a position to
  draw a line, `unreadable` for a file that did not decode, and `indoor` for a
  ride recorded over no ground, regardless of what it stored; a served line
  carries `stored`. Only an activity of another target, or one this service
  holds no summary for, is `404`.

  An indoor ride Zwift or MyWhoosh recorded is the one `indoor` ride served a
  line, which its graphs are drawn along as well. It keeps `state: indoor` — it
  was ridden over no ground, and its line is never drawn over a basemap. In a
  Zwift world this service knows the bounds of it carries, beside the line, `properties.world`:
  the world's id and name, the corners its coordinates fall between, `mapUrl`,
  the route below that serves that world's map artwork, and
  `imageQuarterTurns`, how many quarter turns clockwise a reader turns that
  artwork by before those corners describe it — Zwift draws the newer worlds'
  minimaps a quarter turn from the frame their coordinates are quoted in. The
  line is drawn over that artwork. In any other world, which is every MyWhoosh
  one, it carries no `properties.world` and is drawn on a plain background. An
  indoor ride a head unit recorded carries neither.

  A MyWhoosh ride carries `properties.roads` instead where its world is known: the
  world's name and the lines of its roads, drawn beneath the ride. MyWhoosh names
  no world, so the line itself is laid over each of them, first where that world
  is and then moved without being turned, because some rides are recorded
  hundreds of kilometres from the rest of theirs. Roads are served where the
  ride is at least 4 km long and half of it runs within 20 m of a road. A ride
  that had to be moved must also touch at least 50 different squares of 100 m,
  because laps of a short road fit some road in most worlds, and its median
  distance to the roads must be 1.8 times and 10 m smaller than at any other
  position, in another world or more than 300 m away in its own. A ride that fits
  none carries no roads, because wrong ones would be worse. The roads are a small table kept in this
  repository, copied from the Bilifit project under its licence, and coarse: about
  one point every 300 m.
- `GET /v1/zwift/worlds/{worldId}/map` returns one Zwift world's published map
  artwork, relayed from Zwift's CDN through this origin: the CDN sends no CORS
  header, so a browser cannot read it directly, and relaying also keeps which
  world a rider is looking at from reaching a third party. Each world's image is
  fetched once, held in memory, and answered from there afterwards; a failed
  fetch is not kept. Read-only and identity-gated like every other `/v1` route,
  cached privately for a day and revalidated by an `ETag` over the bytes. A
  world this service's table does not name is `404`. The bounds and image names
  are a small table kept in this repository, copied from the `zwift-data`
  package, not a runtime dependency; the quarter turns beside them are this
  service's own, measured by which turn puts a recorded ride on the artwork's
  own roads.
- `GET /v1/activities/{activityId}/series/{series}` returns one named series of
  that activity's samples — `heartRate`, `cadence`, `power`, `temperature`,
  `speed`, `targetPower` or `aheadOfPrediction` — indexed 1:1 with the coordinates the track
  endpoint serves, `null` where that sample recorded nothing. Every one but
  `speed` is read from the samples as recorded; `speed` is worked out from the
  distance covered between one sample and the next, in kilometres per hour, and
  has none at the first sample or across a pair whose clock did not advance. A
  reading of nought is a reading — a stopped rider's cadence — and never stands
  in for an absent one. `targetPower` is the power a structured workout
  prescribed for that record, carried by almost no ride. `aheadOfPrediction`
  is not read from the samples: it is seconds ahead of the matched route's
  predicted moving time at the place along the route the ride had reached
  ([measurement.md](measurement.md#ahead-of-prediction)), `404` for a ride
  with no forward match or no odometer, and for a route with no prediction
  for its stored line or whose line has moved since the ride was read along it.

  On an indoor ride, `power` and `cadence` also carry `shortDrops`: the
  stretches of up to ten seconds over which the sensor dropped out while the
  rider pedalled on ([measurement.md](measurement.md#sensor-drops)). `power`
  also carries `longDrops`, for stretches of up to thirty seconds. `values`
  stays as recorded, and so does every figure worked out from the ride; only
  the line in the chart runs straight across a short drop and leaves a long one
  blank.

  One request names one series and receives that series alone: a ride can hold
  twenty thousand samples, and nothing of this is bundled into the track
  response or into any listing. A series no sample of the ride recorded is
  `404`, which is what tells a bicycle with no meter from a meter that dropped
  out; a `speed` no pair of samples could yield — a ride that recorded no
  distance — answers the same way rather than as a column of nulls. It is
  scoped exactly as the track is, and answers `404` on the same terms.
- `GET /v1/activities/{activityId}/splits` returns that activity cut into
  kilometres, in the order they were ridden: for each, how far it covered, the
  moving seconds it took, what it climbed, and — only where its samples carried
  the sensor — its mean heart rate and its mean **measured** power. An estimate
  worked out from the track never feeds that last figure, exactly as it never
  feeds the ride's own average. The climbing is counted with the three-metre
  hysteresis the rider's own head unit agrees with, over that stretch's own
  samples, so a flat kilometre's barometric wobble reads as nought rather than
  as climbing.

  The stretches are cut by the bicycle's own odometer rather than by the
  distance between recorded positions, so the table agrees with the distance the
  ride is listed at. They are measured from the first sample that carried a
  distance, not from nought, so a ride whose odometer was already running is
  still cut from where its own samples begin. The seconds are moving ones: a
  pair of samples the odometer did not advance over is a rider standing still
  and is left out, which is what keeps a café stop from reading as a slow
  kilometre. A pair whose clock did not advance either — two records in the same
  second, or a device correcting itself mid-ride — times nothing rather than
  nought or less, on the same terms the `speed` series refuses one a speed. A stretch nothing was recorded across — a gap in the recording —
  keeps its place in the list and carries nought rather than handing its ground
  to a neighbour. A ride's last stretch is whatever was left over, which is what
  its own distance says.

  Nothing about it is stored: it is a fold over the samples at read time, on the
  same rows the series endpoint reads. A ride whose samples are not stored, and
  one that recorded no distance to cut by, is answered with an empty list rather
  than an error — a splits table with no rows says what it needs to. It is
  scoped exactly as the track is, and answers `404` on the same terms.
- `GET /v1/activities/{activityId}/heartRateDistribution` returns how long that
  activity held each whole heart rate, lowest held first: the seconds held at
  and above the lowest bin, through the highest, nought where the ride passed
  through a beat without stopping there. Folded by the same held rule and over
  the same capped series its time in zones is, a reading counting toward the
  whole beat at or below it. Nothing about it is stored: it is a fold over the
  ride's recorded samples, positioned or not, at read time. It is served only
  where that ride's zones are served — withheld with them below the coverage
  floor, absent for a ride nothing was derived for — and `404` otherwise. The
  cap uses the maximum heart rate the zones were derived against, so the two
  agree even after a profile change until the ride is re-derived. The totals
  agree exactly; a reading the cap interpolated to a fraction of a beat can land
  in the whole beat below a zone bound it cleared, so a page colouring whole
  beats by zone may place those few seconds one zone lower. It is scoped
  exactly as the track is.
- `GET /v1/providers/{provider}/sourceRoutes/{source-route-id}/routes/{stage-order}`
  returns stored route metadata, not edit controls. Two further shapes of this
  address redirect to it with `308`.
- `GET /v1/providers/{provider}/sourceRoutes/{source-route-id}/routes/{stage-order}/geometry`
  returns the stored geometry of one route for map rendering, together with the
  surface classification of that geometry when one has been cached, and — when
  the ride model has predicted this exact geometry with the coefficient pair in
  force — the predicted cumulative moving time at each coordinate, indexed
  1:1 with the geometry. It is omitted, never empty, for a route nothing has
  predicted yet.
- `GET /v1/webui/config` returns the settings the browser UI needs at runtime so
  the built assets stay static: the list of basemaps the map may be switched
  between — each with its name, style URL, optional dark style URL, and whether
  its cartography is dark in either colour scheme — and the source provider's
  base URL. The list is never empty, and its first entry is what a browser that
  has chosen nothing loads. The base URL is the whole of what is sent about the
  provider; the page builds a route's link back to its source route from it. It
  is omitted when unconfigured, and the page then shows no such link. It says
  whether planning is configured and not switched off, so the page offers the planner only where a
  routing engine will answer it, and only to an admin, and whether recorded
  rides are in use ([features](configuration.md#features)). It also
  reports the signed-in subject's display name: the ID token's email, else its
  name, else the bare `sub`. It names the service's own IANA time zone, so the
  page can bucket by day, week, and month the way the service itself does.
- `GET /v1/settings` (admin-only) returns every setting an operator may change while the
  service is running: the synchronisation settings, the notification settings,
  the basemap list, the surface settings, the Wahoo application, the source
  libraries, and — read-only — the ride model's coefficient pair, whether it is
  the built-in default or a calibrated one, and what that calibration read. It
  is one document and the whole of it every time, whichever section is about to
  be edited. Which targets exist is not
  among these settings: each is created by its own owning subject, on their own
  first connection, not written here.

  It carries **no credential value**. It reports, per stored credential, whether
  one is set at all, and it names what is still to be entered: everything a run
  needs, and the Pushover credentials while notifications are on. It carries no
  static configuration — [the configuration
  specification](configuration.md#runtime-settings) states which settings live
  here and which stay in the file.
  Each activity also carries what its recorded samples and the rider's profile
  say about how hard it was, where anything was worked out: time in each of five
  heart-rate zones, and training load on two scales side by side — Banister's
  TRIMP, which needs a maximum and a resting rate, and hrTSS, which needs a
  lactate threshold and a resting rate. hrTSS scores the share of the rider's
  threshold reserve their mean rate held, not that rate over their threshold: a
  heart rate does not fall to nought as power does, so the bare ratio scores an
  easy ride as most of a threshold effort. A ride carrying measured power, for a rider who has entered
  a threshold power, also carries its normalized power, intensity factor and
  power TSS; an estimate worked out from the track never feeds those. Each part
  is absent on its own rather than sent as a zero, a ride nothing was worked out
  for carries none of it, and the zones are cut from the threshold rate where
  the profile has one and from the maximum otherwise. A heart-rate reading
  above the profile's own maximum is a sensor fault rather than a rider: it is
  interpolated across before any of this is worked out. Zones, TRIMP and
  hrTSS are all withheld together when the heart-rate strap covered under 90%
  of the ride's moving time, and normalized power, intensity factor and power
  TSS likewise when the meter did; a ride withheld this way contributes
  nothing to any training-load trend built from it. What computes them, and when, is
  [`activity:derive`](task-layer.md).

  Each series' own coverage — the share of the ride's moving time it held a
  reading for — is served alongside every figure built on it, whether or not
  that figure cleared the withhold threshold: `heartRateCoverage` beside the
  zones, TRIMP, hrTSS, average and maximum heart rate, and `powerCoverage`
  beside normalized power, intensity factor, power TSS and average power. A
  figure served at, say, 92% coverage is still most of the ride rather than
  all of it, and the share says so without the rider having to take a plain
  average on faith. Never beside maximum power: that figure is always the
  device's own session maximum, not one the recorded series yields, so
  `powerCoverage` is not a fact about it. Absent for a series with nothing to
  hold a reading of at all, absent as well when the ride's own moving time is
  not yet known (a share judged against an unknown whole is not a share), and
  `powerCoverage` is never served beside an estimate: it describes a meter's
  own coverage, never the estimate's.

  Decoupling and heat drift (§Decoupling and heat drift, measurement.md) are
  each built from more than one of these series and carry no coverage field
  of their own; a reader of either takes the lesser of `heartRateCoverage`
  and `powerCoverage` as its share. Heat drift is additionally withheld below
  the same threshold on all three series it needs, including temperature,
  which this service otherwise tracks no coverage share for.

  Beside those are the plain figures the ride's own sensors came to with no
  profile involved: the mean of its heart-rate, cadence and measured power
  samples, the highest heart rate it reached, and the highest speed it reached.
  Each is the device's own session figure where the file's session message
  declared it, and otherwise worked out by the same task from the same stored
  samples, by the rules below. A session figure of nought counts as not declared,
  here and for every session mean, peak and calorie count this section names:
  some platforms fill the ones they did not work out with it. A cadence of nought
  is the rider not pedalling
  rather than pedalling slowly and is left out of that mean, which is the figure
  a platform working from the samples reports; a head unit's own cadence average
  runs a few rpm above it by a rule of its own, and is what its rider and its
  maker's app show. A measured power of nought is left in, freewheeling being
  part of what a ride averaged. A sensor that read nought throughout recorded
  nothing, and has no mean at all. Each is present only where the ride carried
  that sensor, or the file declared it, and an estimate never feeds the average
  power — a bicycle with no meter has none. Average speed is the device's own
  where the file declared it, and otherwise the distance and moving time the
  activity already carries, divided — known even for a ride whose recorded file
  was never readable. The highest speed is the device's own session maximum
  where declared, and otherwise worked out from the device's own speed reading
  where any record carried one, and otherwise from distance over time; a reading
  past a plausible ceiling is dropped as a clock or odometer fault rather than
  counted as the ride's peak (see [measurement.md](measurement.md)). The lowest
  heart rate, the highest cadence, the highest power and the threshold power set
  on the head unit at the time are served only where the file's session message
  declared them: no fallback is worked out for a figure the samples alone cannot
  answer. The device's own time in its own heart-rate zones, and the heart rates
  it cut them at, are served beside the profile-cut `zoneSeconds` and
  `zoneBoundsBpm` above, which remain what the load figures on this page are
  worked out against and what the page shows by default.

  Each activity also carries a one-line summary of the weather it was ridden
  through, where that was asked about: the range the temperature moved over, the
  mean wind, the whole of what fell, and the worst of its hours' weather codes —
  the worst rather than a mean, because half a ride in rain was ridden in rain
  and a mean of two codes names no weather. It is absent both for a ride nobody
  has asked about and for one that was asked about and had nothing to answer.

  A ride carrying no meter, for a rider who has entered both masses, carries
  `estimatedPowerWatts`, its estimated power while pedalling, from the force
  balance in [measurement.md](measurement.md) §Estimated power at the rider's
  own bicycle numbers, and `estimatedPedallingShare`, the share of the ride's
  estimated samples the rider was pedalling through, which the estimate is
  averaged over. Named as an estimate everywhere; never normalised, never
  scored, never an input to a training load; absent for a ride that measured
  its own power.

  Every activity also carries `estimatedCaloriesKcal` where it has a positive
  average power — measured, or else the estimate above at a positive
  pedalling share — and a positive moving time: the energy that implies at a
  fixed gross efficiency (see [measurement.md](measurement.md) §Estimated
  calories). Never replaces the ride's own `caloriesKcal` — served beside it
  where the device also reported one, purely for a rider to compare the two,
  and on its own where it did not; never stored, never mixed with either
  figure above.

  Each activity that has one also carries its `analysis`: the plain-text
  summary a language model wrote about the ride, at most two thousand characters, with
  the model and prompt revision that produced it and when, and, from prompt
  revision 3, the whole document it answered with — the kind of ride, a
  headline, that summary, its effect on the rider's load, highlights, concerns,
  the next session with any rest it suggests, and the figures it wanted and
  lacked. An older analysis carries its text alone. It is absent for a
  ride not yet analysed, for a ride its derivation yielded nothing for, and
  for every ride of a deployment that never configured a token; removing the
  token stops new analyses and leaves stored ones served. It is text for the
  rider to read and is never an input to any figure this service serves. The
  bound is what lets it ride on the list: it is asked for as one short
  paragraph, and an answer over the bound is refused rather than stored.
- `GET /v1/settings/rider` returns the signed-in rider's own parameters —
  maximum, resting and threshold heart rate, functional threshold power, rider
  and bike mass, and the bicycle's drag area and rolling resistance — every one
  of them optional, so a parameter the rider has not entered is absent rather
  than zero. It is answered for the **caller's own subject only**: no session
  reads another rider's profile on this path, an administrator's included, and
  a subject that has entered nothing reads an empty profile rather than a
  `404`.

  Beside the stored parameters it carries what the caller's own rides of the
  last ninety days suggest some of them could be: the highest heart rate held
  over a rolling minute, the best rolling twenty-minute average heart rate
  unscaled, the greater of the best twenty-minute average power taken at 95%
  and a ramp-test estimate off the best minute, and the rider's own stopping
  habit. All are read over the caller's own targets and are display only —
  nothing uses one until the rider has saved it as their own value. A
  parameter no ride carried a sensor for is absent rather than zero, and a
  rider with no target yet is answered with no suggestions.

  The FTP suggestion alone reaches back twelve months when the ninety days
  yield no FTP estimate — a rider whose only meter is an indoor trainer rides without one
  all summer — and carries the start of the ride it came from, whichever window
  supplied it. Beside it sits the FTP the caller's own Zwift profile held at the
  last Zwift poll, with when that poll read it: offered, never applied, and
  answered from the store — this path never calls Zwift. It is absent when the
  last poll's profile held no positive figure, and changing or removing either
  Zwift credential removes it, which a poll still in flight cannot undo.

  The stopping habit is the median and quartiles of stopped seconds per moving
  hour — elapsed time less moving time, over moving time — across the caller's
  own outdoor human-powered rides in that window, counting only rides of at
  least a kilometre and a minute of moving. It is measured over the caller's own
  targets alone and never pooled across riders, and it is absent below five such
  rides, which leaves a new rider the seeded figures.
- `GET /v1/places/reverse` and `GET /v1/places/snap` (both admin-only) serve
  the planner's own two lookups, each over a required `latitude` and
  `longitude` query pair bounded to ±90 and ±180. Reverse names the place at a
  coordinate from the configured Photon geocoder, answering a `Place` with an
  absent name where Photon knows of nowhere there, which open country
  legitimately is; it is registered only where `planning.photon_url` is
  configured, otherwise `404`, and a lookup Photon refuses or cannot answer is
  `502` carrying a category and nothing of its response. A name already kept
  is answered without asking Photon, paused or not. A coordinate outside the
  enabled regions is never asked about: it answers a name already kept, or
  none. Snap moves a planned
  waypoint onto the point of the nearest way the local surface map holds,
  within 50 m — twice the surface matcher's own radius, because a click on a
  map is coarser than a GPS fix — and never out of the enabled regions,
  answering the coordinate unmoved where
  nothing is that close or the map has not been built, which is an answer and
  not a failure; it is registered alongside the plan endpoints whatever the
  surface map's own state, and a failure reading the map is `503`. Both are
  `400` on a coordinate that is missing or out of range.
- `GET /v1/regions/borders` (admin-only) serves the outlines of the regions its
  repeated `region` parameter names, 1 to 100 of them, for the planner and the
  settings to draw. They are the embedded borders the limit itself is read
  from, public OpenStreetMap data as Geofabrik publishes it, and no route's
  geometry. A region without a border is left out of the answer.
- `GET /v1/places/search` (admin-only) finds places by name for the planner:
  a required `query` of 3 to 200 characters once trimmed, and an optional
  `latitude` and `longitude` pair, given together or not at all, that the
  answer is biased towards without being confined to. Places outside the
  enabled regions are left out: Photon is asked within the rectangle around
  them and its answers are held against their borders. It answers a
  `PlaceSearch` of at most six `PlaceMatch` entries from the configured Photon
  geocoder, each a name, the wider places it lies within where Photon holds
  any, a `kind` the planner draws an icon for, and its point; no match is an
  empty list, not a failure. It is registered only where `planning.photon_url`
  is configured, otherwise `404`; a malformed query or a lone coordinate is
  `400`, and a search Photon refuses or cannot answer is `502` carrying a
  category alone. Neither the query nor the point is logged, and nothing
  about a search is cached by the service.

  **Pausing the geocoder.** After Photon answers `429`, neither endpoint asks
  it anything for as long as its `Retry-After` says, up to a day, or for one
  minute where it gives no usable time. The first call after that goes through
  as a test while any others wait for its outcome. An answer returns
  everything to normal; another `429` pauses for twice as long as before, up
  to 15 minutes, or for as long as Photon asks where that is longer; no
  answer, or a `5xx`, fails the waiting calls with it and leaves the next new
  call to be the test. A test only its own caller abandoned passes to a
  waiting call. Calls already sent when a `429` arrives cannot be taken back,
  but their own refusals do not lengthen the pause as a refused test does. A
  call refused by a pause is `503` with the code `geocoding_paused` and a
  `Retry-After` in whole seconds, which the planner waits out before asking
  for a missing waypoint name again. The pause is held in memory, so a restart
  ends it.
- `GET /v1/weather` returns an hourly forecast for up to 48 repeated `point`
  values, so the page can show a ride's weather without reaching Open-Meteo
  itself. Each `point` is `latitude,longitude,time`: decimal-degree latitude
  and longitude, and a full RFC3339 timestamp with an offset (or `Z`) and
  seconds. Each point is answered with the single hour of its own
  coordinate's series nearest its own requested time — never Open-Meteo's
  field names or its raw payload. A malformed point, more than 48 of them, or
  a window Open-Meteo could not answer is refused as `400` before any
  outbound call; a provider failure is `502`, carrying no upstream response
  text. A forecast may be reused by the caller's own browser for fifteen
  minutes (`Cache-Control: private, max-age=900`); a refusal or failure
  carries `no-store` like every other answer. The service itself may answer
  from a forecast it fetched for the exact same request within the last
  fifteen minutes, shared across every rider, so an answer can be up to that
  old.

The endpoints below that change state — the task runs, the schedule switches,
the reprocess and re-analysis requests, and the settings write — additionally require the
browser origin described above, and answer 403 without it.

- `POST /v1/tasks/{name}/run`, and `/run/{argument}` for one over an argument,
  start a single attempt of a background activity. It returns `202 Accepted`,
  or `409 Conflict` when that exact work is already happening or something it
  needs is held by another run. A name this build does not register is refused
  as `404`.

  `activity:record` is answered `404` for every caller: its argument names a
  workout the Wahoo receiver learned of, which no browser can name, and the
  poll is what a rider or an admin asks for instead.

  An argument is the task's own to interpret, not this surface's — except for
  `sync:target`, `sync:clear`, `activity:poll`, `zwift:poll` and `mywhoosh:poll`,
  where it names a target and
  this surface refuses it before the task layer ever sees it. An admin may name
  any target, and for all of these but `sync:clear` may leave the argument
  empty, meaning every target. A
  non-admin's argument must be their own subject; anything else, the empty
  argument included, is answered `404` the same as a name that does not exist,
  so a non-admin cannot learn which other targets exist.
  Every other task is service administration: a non-admin asking for one — the
  source read, a surface rebuild, `sync:clear`, any of them — is answered
  `403`, the target-scoping `404` above taking precedence where both apply.

  Past that gate, a target that does not exist is accepted and recorded as
  `skipped` rather than refused: the refusal that matters is in the service — a
  clear or a reconciliation of a target that does not exist does no work. The
  attempt is recorded in `task_runs`, but nothing on this surface reads it
  back; an operator learns of a typo'd target only by the reconciliation it
  never produces.

  `sync:clear`, which no API token may start, deletes every route this service
  owns from one target and forgets that target's route mappings. It is the one
  deletion the per-target deletion limit does not bound, and nothing schedules
  it. It still deletes only routes carrying an external ID this service issued,
  and leaves the stored library untouched, so the next reconciliation rebuilds
  the target.
- `GET /v1/tasks` (admin-only) lists what this build registers: whether each has a schedule,
  whether that schedule may start it, how many attempts are in flight, and when
  the first scheduled run is due. `GET /v1/tasks/runs` pages what those
  activities have been doing, newest first, and is admin-only too.
- `PUT /v1/tasks/{name}/schedule` (admin-only) sets whether the schedule may start one task,
  and answers with the registered tasks as they now stand. It governs unattended
  runs only.
- `POST /v1/providers/{provider}/sourceRoutes/{source-route-id}/routes/{stage-order}/reprocess`
  (admin-only) asks for one route to be worked out again from scratch and starts the read
  that will do it, as `sync:source` run on that stage's behalf. What the targets
  hold follows from that read. It returns `202 Accepted`, or `404` for a
  route that is not in the stored inventory.
- The plan endpoints (all admin-only) are the one place a route is written.
  `POST /v1/plans/route` is a preview: waypoints and a profile in, the
  normalised geometry with its distance and ascent out, nothing stored. It is
  a `POST` that makes the service do outbound work, so it is Origin-checked
  like every state-changing request, storing nothing notwithstanding.
  The preview and every response that carries a plan's geometry, that is the
  single-plan read, create and replace, optionally classify that geometry
  against the current local OpenStreetMap index.
  The surface is omitted when the index or classification is unavailable;
  classification failure never blocks routing or saving, and no classification
  is persisted with the plan.
  Every response that carries a plan's geometry also carries its
  `descentMetres` beside `ascentMetres`; `movingSeconds`, the whole line's
  predicted moving time from the same forward model a stage's is predicted
  with, absent where the geometry cannot be predicted; and one
  `waypointProgress` entry per waypoint, in routed order, giving how far into
  the line it falls and the moving time predicted to reach it, both read along
  the routed line rather than between waypoints. `movingSeconds` and
  `waypointProgress` are predicted afresh on every read and never stored, so a
  calibration change is reflected the next time a plan is read; `descentMetres`
  is measured the same way, from the stored geometry. A response also carries
  `pushing`: the windows of the line, in metres from its start, where the
  routing engine's own access rules refuse a way to bicycles and price it for
  feet alone, scaled from the engine's own length onto the plan's normalised
  one, and absent where the line runs along no such way. Unlike descent and
  the predictions, `pushing` is measured only when a plan is routed — preview,
  create, and replace — and is then stored with the plan, because only the
  engine's own answer at routing time says which ways it ran along.
  `GET /v1/plans` lists every plan with its summary and whether it is
  published, and carries no geometry; `GET /v1/plans/{plan-id}` returns one
  plan's waypoints, profile, name, published state, version, and its stored
  geometry, because a draft is in no inventory for the geometry endpoint to
  serve. `POST /v1/plans` creates a draft, routing the waypoints server-side
  first. Both carry `cues`, whether the plan's course carries the routing
  engine's turn instructions as cue points, off when absent; a plan read says
  whether it does and how many turns the engine gave for the line. A plan read
  and a preview both answer `turns`, those instructions placed and worded by the
  function that writes them into the course, whether or not `cues` is on: a
  stored plan's are the ones its course holds, a preview's the ones a save of
  it would store. A waypoint
  may be marked `straight`, making the leg that arrives at it a straight line
  the engine draws rather than routes (never the first waypoint's), and a plan
  may carry up to 20 `avoid` circles of 10 m to 5 km the engine keeps the route
  out of, ignoring one that holds a waypoint. Both are stored with the plan,
  sent again on every route of it, a preview's included, and returned on a
  plan read.
  `PUT /v1/plans/{plan-id}` replaces one plan whole, published state and cue
  switch included, and `DELETE /v1/plans/{plan-id}` removes one; both carry the
  version last read as `If-Match`, and a stale version is refused with `412`,
  so one admin can neither overwrite nor delete what another has just changed.
  A replace routes the waypoints again, unless the stored line leaves the
  enabled regions and neither waypoints, avoided circles nor profile changed:
  that plan keeps its line, turns included, and the engine is not asked.
  Planning stays inside the enabled regions
  ([configuration.md](configuration.md)). A waypoint outside them is refused
  before the engine is asked, in a preview as in a save. A routed line that
  leaves them, straight legs included, is answered to a preview with `outside`
  naming each stretch and the waypoints it lies between, and is refused by a
  save. A stored plan that lies outside, which only a change of the regions
  causes, carries `outside` too; it can be renamed, unpublished and deleted, but
  a draft outside is not published. Each refusal is `400` with the code
  `outside_regions`, and names waypoints by number and never by place.
  A stored replace or delete starts `sync:plan` over that plan's id; a start
  refused because other work holds the inventory is left to that task's own
  schedule. `GET /v1/plans/{plan-id}/delivery` reports, per connected target,
  whether it holds the plan's current revision, is owed a write or removal, or
  failed the last push of this revision (with the failure category), or holds
  no copy and is owed none; it is read from stored state and asks no target
  anything. The whole group is absent, answering `404`, when no routing engine is
  configured, and a routing failure is `502` carrying a category, `routing_busy`
  when the engine asked to be retried later or was too busy to answer, which
  includes a request it killed under load and one that outlasted this service's
  timeout, and `routing_failed` otherwise, and nothing of the engine's response.
  The planner asks again for a preview answered `routing_busy` at most twice,
  waiting longer each time, and drops the retry once the plan is edited; a trace
  pauses instead. A plan
  carries no credential, no rider's data, and
  no geometry beyond the one the engine returned for its waypoints. These seven
  operations and the planning flag are in
  [`api/openapi.yaml`](../../api/openapi.yaml), which is normative for their
  request and response shapes; this prose states the rules those shapes serve.
- `POST /v1/activities/{activity-id}/reanalyse` (admin-only) asks a language model
  once more about one ride of the target the activity list would serve, as
  `activity:reanalyse` over that ride. It returns `202 Accepted`, `404` for a ride
  that target holds no derived figures for or when no Claude API key is configured, and `409`
  while another activity task holds the rides.
- The settings are written one section at a time (admin-only), over one endpoint per
  section: `PUT /v1/settings/wahoo` for the registered application,
  `/v1/settings/sources/{provider}` for one library and the account it is read
  with, and `/v1/settings/notifications`, `/v1/settings/basemaps`,
  `/v1/settings/surface`, `/v1/settings/sync` and
  `/v1/settings/features` for the rest. The `{provider}` a source path names is one of the libraries the
  service reads; any other is refused. Writing the surface section also asks for a
  surface-index rebuild when it changes which regions are named, or when the live
  index was built from other regions than the ones named: the next scheduled run
  is otherwise up to a rebuild interval away. The lists are compared as sets, so
  neither a new order nor a new cadence alone asks for one. A rebuild already
  under way read its regions when it started, so the one asked for
  [waits for it](task-layer.md#mutual-exclusion): the last list saved is the one
  that ends up built.

  Each replaces the whole of the section it names. A body naming only some of
  that section's fields is refused. Sections the request does not name are not
  merged and not touched: a section is edited by the endpoint that owns it or not
  at all. The edit is applied to the settings as they are at the moment of the
  write.

- `PUT /v1/settings/rider` replaces the caller's own parameters whole, and is
  the one settings write that is **not** admin-only: it is written over the
  session's own subject, so a rider edits their own profile and nobody else's.
  It replaces the section whole like every other, so a parameter left out of the
  body is cleared rather than kept, and a value outside the range the contract
  names is refused as `400`. It answers with the profile as it now stands. It is
  what later triggers the recompute of anything derived from these numbers;
  nothing about the profile reaches a log or a notification beyond the fact that
  it was written. Storing a profile also starts
  [`activity:derive`](task-layer.md) over that rider's own targets, because
  everything already derived from these numbers was worked out against values
  nobody holds any more. A refused start means that work is already happening.

- `PUT /v1/settings/rider/credentials/zwift` and
  `DELETE /v1/settings/rider/credentials/zwift` are the same terms again: not
  admin-only, written over the session's own subject, never returned in any
  form, and a save carries only what was typed. The `PUT` writes only the
  fields the body names; a field left out keeps whatever is stored. The
  `DELETE` removes both, which is the one credential a rider can clear from the
  page rather than only from losing the database. `GET /v1/settings/rider`
  answers a `zwift` object naming whether each is set and whether Zwift refused
  the pair at the last sign-in, which a save forgets.

- `PUT /v1/settings/rider/credentials/mywhoosh` and
  `DELETE /v1/settings/rider/credentials/mywhoosh` are the same terms for the
  rider's own MyWhoosh email and password. The `PUT` also forgets what the last
  check came to and starts `mywhoosh:poll` over that rider's own targets, so the
  page can say at once whether the account was accepted; an empty body is how a
  rider asks for another check alone. The `DELETE` removes the session and the
  device id too, and keeps the rides already stored. `GET /v1/settings/rider`
  answers a `mywhoosh` object naming whether each is set and, once the pair has
  been checked, what that came to and when
  ([recorded activities](#recorded-activities)), never whether a session is held.

- `PUT /v1/settings/rider/credentials/wahoo` and
  `DELETE /v1/settings/rider/credentials/wahoo` are the same terms for the
  rider's own Wahoo email and password, which only sign in to the device API
  ([sync-lifecycle.md](sync-lifecycle.md#device-route-identity)). Either one
  also clears the device session and the refusal the old pair earned, and
  removing one account's pair leaves the other's stored. `GET
  /v1/settings/rider` answers a `wahoo` object naming whether each is set and
  whether the last sign-in refused them, never whether a session is held.

  A value the service would have refused at startup is refused here as `400`,
  in a message naming the setting, and what it stores is in force for the next
  request and the next run without a restart. Each changes what the service does
  next; none changes anything it has stored about a route, and none reaches a
  listener address, the browser origin, or the identity gate, none of which is a
  runtime setting.

  Credentials travel with the section that owns them — the client secret with
  the application, an account with its library, the Pushover pair with the
  notifications — and are the one part of a body that is not whole-object: a
  request carries only the ones actually typed into the form, one left out keeps
  its stored value, and one sent empty removes it. A credential offered to a
  section that does not own it is refused as `400`. A section refused for any of
  these reasons stores neither its values nor the credentials it carried.

  Every one of these answers with the same document `GET` returns — every
  setting now in force, not only the section the request replaced — and nothing
  that was submitted as a credential appears in it.

The browser UI is served from the same origin and the same listener: an
application entry document and immutable hashed static assets. Scripts,
stylesheets and WebAssembly are sent Brotli-compressed to a client that accepts
it, from copies made at build time, and as they are to any other client or for
a range request. No other answer is compressed by the service. `/auth/login`
is the one unauthenticated browser entry route, and serves that same entry
document: the sign-in form is the application's, and this service renders no
HTML of its own. `/`, `/routes/{provider}/{source-route-id}/{stage-order}`,
`/routes`, `/catalogue`, `/activities` (its rides at
`/activities/rides`, one ride at `/activities/{id}`) and
`/account` with any tab under it (`/account/{section}`) require a session, and
`/admin` with any tab under it (`/admin/{section}`, tasks among them) requires
an admin session: any other session is answered not found rather than `403`,
since a document is not one of the contract's operations. The former `/sync`,
`/settings`, `/settings/tasks` and `/volume` documents are gone and answer not found. `/` forwards in the browser to `/activities`, or to `/routes`, the library as a list, while rides are [switched off](configuration.md#features); `/catalogue`, a page that is gone, forwards there too, and a `/?route=` link the entry page once handed out forwards to that route's page. A route is read on its own page, reached through the search palette every page opens: it asks the
service for nothing of its own, and the searching, narrowing and ordering it
offers all happen in the browser. For an admin on a deployment that plans, it
also reads the plan listing, to list those drafts and open them in the planner. Account
holds this rider's sync status and history, their own Wahoo, Zwift and MyWhoosh
connections and rider profile, and lists the data sources this service credits, while the service's runtime settings are read and written over the
endpoints above and are the same for every browser. The colour scheme is
neither: it is a control in the bar on every page, this browser's alone, and
kept in its local storage. None of this alters the route or moving-time
contracts, and unknown paths remain JSON `404` responses.

The response schemas are defined in
[the sync lifecycle specification](sync-lifecycle.md). They must never expose
secrets, tokens, or raw upstream response bodies.

Route geometry is served **only** on the dedicated geometry endpoint, a
recorded activity's track **only** on its own track endpoint, and its sensor
series **only** on the series endpoint, one named series per request — all only
to a session belonging to an allowed subject, and only from local stored state.
The admin-only plan responses that carry a geometry — one plan read, the
preview, and the answer to a create or replace, which is the plan as stored —
are the sole addition to that list, and the plan listing is a listing like any
other: it carries none. Neither must ever appear in logs,
notifications, error messages, the status endpoint, or any listing.

The concrete OAuth, sync, persistence, and JSON contracts are defined in the
[sync lifecycle specification](sync-lifecycle.md).

## Configuration and secrets

The concrete file schema and validation rules are defined in the
[configuration specification](configuration.md).

The service has a provider-neutral configuration contract:

- One read-only static configuration file holds what the host has to know
  before the process can serve anything: the two listener addresses, the origin
  a browser reaches the service at, the Auth0 tenant domain, client id and
  optional connection, and the state database's path and key file. Who may sign
  in is not among them — that is the tenant's own Action, not this file.
- Everything that decides what work the service does is not in that file. The
  provider endpoints, source libraries, ride model coefficients, schedule and credentials
  are held in the state database, edited over the settings endpoints, and in
  force without a restart; the
  [configuration specification](configuration.md#runtime-settings) defines them.
  The two optional sections that switch a whole capability on — the Claude
  API key and the planner's routing engine — are the exceptions, because each
  names something the host provides beside the process rather than work the
  service chooses.
  A deployment that has configured none of them starts, serves the settings
  page, and runs nothing. Targets are held in the same database but are not
  among these settings: each is created by its own owning subject connecting,
  not written by an operator. Nor is a rider's own profile or their own Zwift,
  MyWhoosh and Wahoo credentials, all of which are that subject's rather than the
  service's and are read and written per request over the subject that asked;
  the exceptions are the Wahoo device session and refusal, which a target
  run writes over that target's owner, and the MyWhoosh session, device id and
  last check, which that account's poll writes the same way.
- Two sensitive static values are loaded by Koanf from a Docker-style file or
  the documented direct environment variables: the 32-byte state-encryption
  key and the Auth0 client secret. A third, optional one is the operator's
  Claude API key, which enables the ride analysis below and reaches nothing but
  the Claude API. Every other credential — the source
  accounts, the Wahoo client secret, and the Pushover pair — is entered on the
  settings page and encrypted under the state key.
- Dynamic Wahoo refresh tokens are not static configuration. They are encrypted
  at rest in the local state database with an authenticated cipher and the
  state-encryption key. OAuth access tokens are held only in memory. A rider's
  Wahoo device session is encrypted at rest the same way, because it can be
  neither refreshed nor revoked.
- Configuration must not understand `op://`, `env:`, provider URIs, provider
  credentials, fnox, or another provider-specific reference syntax. The service
  stays CGO-free.

Docker Secrets, read-only bind mounts, and direct environment values are valid
secret sources. A deployment tool such as `fnox` may provision files, but does
not become an application dependency.

The static configuration defines two named Wahoo target slots. The target's
actual Wahoo user identity is learned and persisted during OAuth onboarding.
Sync remains disabled until every configured target is authorised.

## Persistent state and recovery

A SQLite database on a Docker volume stores:

- Wahoo target identities and encrypted refresh tokens;
- the plans an admin has drawn: waypoints, profile, name, the routed geometry,
  published state and version, which exist nowhere upstream and are lost with
  the database;
- source route/route identity, source revision, content hash, and Wahoo
  `external_id`;
- a cache of route titles and geometry for the route map view, written
  only when a route's content hash changes and kept in its own table so it can
  be dropped without touching deletion-safety state;
- a cache of the surface classification of that geometry, in its own table for
  the same reason, recorded against both the content hash and the surface-index
  generation it was measured for. The two are not acted on alike: a changed
  content hash withdraws the cached answer, whose ranges are positions in a
  geometry the route no longer has, while a newer index leaves it on display and
  marks the route for re-measurement on the next enrichment pass;
- when the last surface index build finished and which generation it produced.
  The rebuild interval is measured between builds rather than from process
  start;
- the corresponding remote Wahoo route identity where available;
- activities a poll could not read, with how often and how recently each was
  tried, kept apart from the activities themselves;
- the activities the rider's account listed when it was last read in full, and
  when that reading was taken, kept apart from the activities themselves so a
  poll can tell what the account holds without reading its list again;
- last successful source inventory and last sync outcome;
- what the geocoder called each waypoint coordinate it was asked about, bounded
  as [configuration](configuration.md) states; and
- expiring OAuth states.

The database holds no plaintext credential or token. It is intentionally not
backed up.

The schema is versioned by an append-only migration history, and migrations run
forward only. There is no backup, and rollback onto the previous image must
remain possible after a migration:

- every migration must leave the previous release's binary able to read and
  write what it already did — additive with defaults. A migration must not drop
  or rename anything a preceding binary uses, add a `NOT NULL` column without a
  default to a table a preceding binary inserts into, tighten a `CHECK` or add a
  `UNIQUE` index a preceding binary's writes could violate, or change what an
  existing column's values mean; and
- a binary opens a state file up to one migration ahead of itself, and refuses
  one further ahead than that with a distinct error. A release that must stay
  rollable therefore appends one migration.

The rollback path never restores or replaces state; the tolerance is what makes
the previous image usable against a state file the failed deploy migrated.

The initial `golang-migrate` migration is a current-schema baseline at legacy
version 27. Existing databases are adopted only when their
`schema_migrations` watermark is the contiguous legacy sequence through version
27 and their schema matches the baseline; the baseline is then marked applied
without running its DDL. Older, dirty, or drifted databases are rejected.
The schema fingerprint is compared whenever the schema changes hands: on
adoption and after applying migrations. A database already at the current
version opens after an integrity and foreign-key check alone; a manual edit
that leaves both watermarks current is outside what startup detects.

`schema_migrations` remains the compatibility watermark for prior application
releases, while `domestique_migrations` is owned by `golang-migrate`. Each
future migration advances both watermarks at the same version so the previous
release can open a database that is one migration ahead.

Two migrations are recorded exceptions to the first rule.

The migration that gave a route's identity its provider widened the primary key
of `target_stages`, `stage_geometry`, `stage_surface`, and `stage_reprocess` to
include the new column. A binary from before that migration writes those four
tables through `ON CONFLICT (route_id, stage_order)`, and SQLite requires that
column list to name an existing unique constraint exactly, so those statements
do not prepare against the widened key. A rollback across this migration can
still **read** all four tables — no state is lost or rewritten — but cannot
write them, and synchronisation fails until the deployment rolls forward again.

The camelCase HTTP cutover rewrites only the cached JSON bytes in
`stage_surface.ranges`, which keeps existing geometry a raw pass-through
response rather than one decoded and re-encoded by the handler. A binary from
before that cutover serves the new range field names, so a failed deployment
must roll forward after the browser hard reload rather than rolling back across
it. No route data, ownership record, or sync safety state changes meaning.

Both exceptions license the one change each describes, not a general relaxation.
A future migration carries the same obligation to be additive.

The database holds the operator's route geometry in plaintext as a rendering
cache. That is personal data rather than a credential, and losing it is
harmless: the next sync refills it from the source. It raises the sensitivity of
the volume and should inform where the host keeps it.

If the database or volume is lost, the operator must re-authorise every Wahoo
target. The service must reconcile using the Domestique-owned `external_id`
before it creates or removes routes. It must not treat lost local state as
authority to delete routes from a Wahoo account.

## Source and course representation

VeloPlanner is an unofficial, session-cookie-based source integration using a
private account's username and password. Every sync obtains a fresh authenticated
session before listing routes. The source adapter must retain the proven
baseline behaviour for route geometry:

- read VeloPlanner's ordered stages and segments;
- join each stage's decoded `[longitude, latitude, elevation]` points in order;
- preserve elevation when present;
- emit one course per non-empty stage; and
- use the source route ID and stage order as stable identity, never the route
  title.

The service normalizes fully-elevated route elevations before device
export: it samples the elevation profile at 25-metre intervals and applies a
centred 100-metre moving median to remove isolated altitude spikes. It retains
the original route geometry. The resulting profile is the single source for
FIT elevations and Wahoo ascent/descent metadata. Each FIT record carries
cumulative route distance in metres as well as coordinates and elevation, so
Wahoo can derive an elevation profile and gradients. A plan whose cue switch
is on also carries the routing engine's turn instructions as FIT course points,
each on the record nearest its distance along the plan, typed as the turn and
named in a few words ("Left", "Roundabout exit 2"), with the street it leads
onto where the surface index names one ("Left onto Kaiserstraße", "Straight on
Kaiserstraße"; a U-turn names none). The street is stripped of anything
unprintable and cut to 30 characters, so no map name can make a course file
invalid. It is stored with the plan when the plan is saved: a newer index or a
newer release renames nothing already saved, and so rewrites no course. No other
route carries course points, and a device builds its own cues for those. The FIT
adapter uses
[`github.com/muktihari/fit`](https://github.com/muktihari/fit), isolated behind
the course encoder boundary and without vendoring Garmin SDK files or test data.
The source code remains MIT-licensed; third-party notices remain with their
respective dependencies. Operating the service requires compliance with the
[FIT Protocol License](https://www.thisisant.com/developer/ant/licensing/flexible-and-interoperable-data-transfer-fit-protocol-license).

An acceptance test decodes the generated FIT, uploads it to the Wahoo sandbox,
and confirms the resulting course is usable by a Wahoo account; it is run by the
operator, as [the FIT acceptance guide](../fit-sandbox-acceptance.md) describes.
An encoder change is adopted only once that check covers it. No personal route
data belongs in repository fixtures.

Komoot is a second, independent source integration against the same unofficial
category of interface. It is not yet offered to an operator: until the
configuration and composition-root work lands, the purpose and scope above hold
and a deployment mirrors VeloPlanner, and its own plans, alone.

The adapter reads a private account's own email and password, exchanged at
runtime for a session token, with no OAuth machinery involved. Komoot's OAuth2
partner interface is issued only under a partner contract and is not available
to an individual operator; the unofficial and partner interfaces serve the same
documented resource shapes, and only the authentication differs. A Komoot tour
maps to exactly one route: stage order 1, with no name of its own beyond the
tour's. The adapter issues no HTTP method other than `GET`; the session token
Komoot returns is not read-scoped, and a write against it would delete a route
from the operator's own library with no undo.

Both sources hand over geometry and metadata only. Neither source's FIT, GPX,
surface classification, way types, or turn directions are consumed, even where
the provider offers them. The routing engine behind the local provider is not a
source in this sense: its turn instructions are kept with each plan, and reach
a device only for a plan an admin switched cues on for. FIT is produced once, by this service's own encoder,
for every source alike, and surface classification is computed once, against
this service's own OpenStreetMap index, for every source alike. This rule is
provider-agnostic and applies to any future source.

The local provider, `local`, is the third source and the only one with no
upstream. It is not an entry in the configurable source list, which names
upstream libraries and their accounts: naming a routing engine in the static
configuration is what adds it, and every read of every source then reads it
too. Its source route ID is the plan's own identifier in this service's state,
its stage order is always 1, and its source revision is the instant of its
last replace, rendered as RFC 3339 with fractional seconds, so it rides the
Wahoo wire as the timestamp that field expects while two replaces a second
apart still differ; it moves on every replace, name included, so an admin's
edit reaches every target on the next run and an untouched plan is never
re-sent. The version a replace carries as `If-Match` is a separate counter and
never leaves the service. A plan's identifier is drawn at random from the
positive integers below 2^53 when the plan is created — the widest range a
route identifier survives a browser's JSON parse in — never allocated in sequence,
so it is not reused after a deletion and not repeated by a database rebuilt
after state loss: a new plan can never inherit a lost or deleted plan's
external ID and adopt its Wahoo copy. Its inventory is the set of published
plans, read from the geometry
each plan stored when it was saved: a source read never asks the routing
engine. Geometry comes from the routing engine the deployment names — BRouter,
either as a sidecar beside the service ([delivery.md](delivery.md)) or as the
project's public instance, on the terms
[configuration.md](configuration.md#static-fields) states — which answers with
the snapped line and an elevation per point; both are then treated exactly as
a VeloPlanner stage's are, normalised and measured by this service and encoded
by its own encoder. The engine is asked only with the waypoints, which legs
between them to draw straight, the circles to avoid, and the profile; no plan
name, rider, or stored route leaves the service for it, and with a public
instance those are the whole of what leaves the host.

## Wahoo synchronisation

Wahoo is the only destination. The service uses the approved confidential Wahoo
Cloud application with `routes_read`, `routes_write`, `user_read`, `workouts_read`,
and `offline_data` scopes. Changing the requested scopes requires every configured
target to complete OAuth again.
The configured Wahoo environment may be sandbox; it is valid for this service
within its lower rate limits.

For every route and Wahoo target, Domestique derives a deterministic
`external_id` from the source route ID and stage order. It supplies that ID and
the source revision as `provider_updated_at` when it creates or updates a FIT
route. A changed route updates the existing owned Wahoo route rather
than using an upload-and-delete replacement.

OAuth refresh is serialised per Wahoo account. A refresh token returned by a
successful refresh replaces the prior stored token atomically before any later
request can use stale credentials. The Wahoo application is rate-limited across
all configured targets: API calls are serial, obey advertised limits, and resume only
when safe to do so.

An access token is held in memory for as long as Wahoo says it lasts and reused
across runs and polls; a new one is requested only once the held one is spent or
none is held. This is a correctness requirement rather than an optimisation.
Wahoo caps how many unrevoked access tokens may exist for one application and
one user, and offers no way to revoke a single token — only a deauthorization
that revokes every token the application holds for that user. A token minted per run and per
poll therefore fills that cap, at which point Wahoo issues no further token for
that account and the target can neither refresh nor be reauthorized until the
rider revokes the application's access. A reply that states no expiry is not
held, because nothing can then know when it stopped working.

Where the token endpoint refuses, the refusal is logged as a category in this
service's own vocabulary — never the reply. Wahoo does not keep to the OAuth
error codes, and an exhausted token quota is the one refusal an operator cannot
act on from here, so it is named rather than left among the rest.

Domestique deletes only Wahoo routes it owns through its `external_id`. A
route deletion removes the corresponding owned Wahoo route from every
target. It never deletes manually created Wahoo routes.

## Recorded activities

Domestique stores a summary of every activity the rider's own Wahoo account
recorded and of every indoor ride their own Zwift or MyWhoosh account recorded, against the
target that owns them: when it started, its distance, moving and elapsed time
and ascent, and the provider's own summary document. Each activity records
which provider it came from; everything downstream — derivation, training load,
the ride page — reads both alike. Those four totals are the provider's own
summary figures until its FIT file's samples are read, at which point its
session message's own figures overwrite them; a file that never reads leaves the
provider's summary as the last word. An activity is the owning target's, the
same as its routes are, and is served only to the subject that owns that target
or to an admin.

Polling only adds. An activity the account no longer lists is never removed,
and a summary read again replaces the row it already had. A summary the
account's listing itself carries is stored from it, at no further request; the
rest are requested one at a time, oldest first, and no further one is requested
once those requests and the listing requests before them reach the Wahoo
application's five-minute window of twenty-five, because that window, and the
hourly and daily ones beyond it, are shared with every target's reconciliation;
a longer history fills in over successive polls rather than spending the window
at once. A listing whose pages alone exceed the window is paced by the client's
own throttle. A poll that fails part way keeps what it already stored.

Those summaries are chosen from the account's list as the service last read it
in full, which it keeps rather than re-derives. A poll with a reading less than
a week old reads the first page of that list, which costs one request and
carries the account's own count of activities; it then reads the whole list only
when that count differs from the reading it kept, or when the first page holds
an activity that reading did not. A reading older than that, or a target with
none, is read in full without asking the first page first. Otherwise it works from what it kept,
so a long history is read once and filled in over the polls that follow rather
than re-read by each of them.

What is compared is the account against its own last reading, not against what
the service has stored. A ride the rider deletes after it was stored leaves the
service holding an activity the account no longer lists — which it never removes
— and comparing against those rows instead would leave a disagreement no poll
could settle, and so a full reading on every poll thereafter.

The count is what carries that comparison: an activity may be added out of order
or recorded with an earlier start than the ones already stored, and either still
changes how many the account holds, wherever the provider then lists it. What
the count cannot show is one activity added and another deleted between two
polls, which leaves it unmoved. Reading the first page catches such a pair when
the provider lists the addition there, and the week bounds how long one it does
not stays unnoticed; neither can excuse a reading the count called for, so no
ordering the provider might give its list is relied on for correctness.

An activity a poll set aside as unreadable stays in the kept reading, so its
retry is offered from there when its backoff has passed even though no poll in
between read the account's list again.

A trainer ride recorded in Zwift or MyWhoosh is usually recorded a second time by the
Wahoo-linked head unit. The two are one ride, and the platform's file is the one
kept: it carries the power channel the trainer measured. Once that file has been
downloaded and decoded and holds samples, and not before, the Wahoo ride that
started within a minute of it is removed with everything derived from it. Until
then, and for good when the file cannot be read, the Wahoo ride stays and is the
one the diary lists. A later Wahoo poll or webhook passes over a ride whose start
coincides with a stored ride of either that holds samples, before the summary
request, so the copy costs no Wahoo quota. Until that ride holds samples, the copy
is stored as any ride is: it may be the only recording with data. This is the one place a poll
removes an activity, and it removes the copy rather than the ride. A rider who
deletes that ride later is given the Wahoo copy back by the next poll,
which is why nothing is tombstoned.

An indoor ride is ridden over no ground. It is asked nothing about the weather,
attributed to no library route, timed over no climb and shown no map of the
ground — its coordinates are a virtual world's, and a real map, a real forecast
or a real route matched against them would all be false. A Zwift ride in a
world this service knows is drawn over that world's own artwork instead, which
is the only map its coordinates are true against, and a virtual ride in any other
world on a plain background. Which rides those are follows
from the recorded workout type, so a Wahoo trainer ride is treated the same as a
Zwift one. Its samples, including power and heart rate, are stored and derived
exactly as an outdoor ride's are. A MyWhoosh ride is stored under the same
indoor type and has no artwork: MyWhoosh publishes no map this service could
draw it over, so the roads this service knows of its world stand in for one.

Once a ride has been derived, and where the operator has configured a Claude
API key, `activity:analyse` asks a language model what to make of it
([the task](task-layer.md#the-registered-tasks)). What leaves the host is
everything this service holds about the ride short of where it was: the
ride's own recording as a series of five-second means without its coordinates
but with the wind's component along each stretch's direction of travel,
its device-declared and derived figures, its splits, its attempts on the
library route's climbs beside the rider's earlier attempts on them, the
structured workout it followed, the weather over it and the library route it
was ridden on, by name; the rider's profile, zone bounds and best power ever;
the rider's recent rides as figures, load timeline, weekly zones and outlook;
and the same target's five most recent earlier analyses so the answer can
speak to a trend — never another target's, whoever owns it; never a coordinate,
the provider's document or the rider's identity. A coordinate is the one thing
withheld because it is the one thing the reading does not need: the route's
name, its climbs and the recording's altitude and grade already say what the
ground was, and a coordinate would say where the rider lives. The request goes
to the Claude API, authenticated by the operator's own key and billed to it per
use, with no tool enabled: the model sees the prompt and answers one document
against a schema the API holds it to, and the sizes the API does not hold it to,
three entries a list and seven days of rest, are applied here —
the kind of ride, a headline, a summary of one short paragraph, its effect on
fitness, fatigue and form, highlights, concerns, the next session, and the
figures it wanted and lacked. That document is stored beside the ride with
the model and prompt revision that produced it, its summary served on the
activity contract as the analysis text, and read back by later prompts alone
— no load, no suggestion and no calibration ever reads it. No run asks again about a ride whose analysis stands. A
profile edit re-derives it but does not re-analyse it; a derivation that
removes the ride's figures removes the analysis with them, and only a later
derivation that gives the ride figures again asks once more. The one request
that asks on demand is an administrator's re-analysis of one ride: it asks about
any derived ride, whenever it started, and sends the rider's fitness, fatigue and
form as they stood at the end of that ride's day rather than today's. It replaces
what stood only with an answer that fits the bound, and leaves the stored analysis in place when the request
fails. The route-scoped reprocess does not reach a ride. A head unit's indoor ride waits, for a rider with a Zwift or MyWhoosh account, until
the copy that replaces it has had a poll to arrive in, so the copy asked
about is the one kept. Only rides started after the
analysis was enabled are analysed by a run: a history ridden before the
key arrives is never backfilled but one ride at a time by that request, so enabling it costs nothing until the next
ride lands. Which
rider a ride belongs to does not change whose key answers: this is one
deployment's operator paying for its riders, so the key is a static secret
and not a rider credential.

Both platforms list newest first. A poll reads back to the first page holding a
ride already stored, five pages at most, and stores what is new oldest first,
only once that whole stretch has been read. A poll cut short therefore leaves no
gap behind a stored ride, and the next one carries on where it ended.

The Zwift adapter stores the rider's own ride and nothing else. The activity
document names other riders — who rode alongside, who gave a ride-on, a
subgroup's results — and none of it is read into memory, persisted, logged or
notified: the adapter decodes into its own narrow shape and stores a document it
composed itself, never the provider's body verbatim. A Zwift account is reached
with the rider's own credentials, held against their subject alone
([configuration.md](configuration.md)); a rider who has entered none is skipped,
not failed, and a refused sign-in asks them for their password again rather than
marking a grant for renewal. The profile request each sign-in already makes for
the rider's player id also yields the FTP Zwift holds for them, which is stored
against their subject with the time it was read, for the settings page to offer
beside their own; nothing else that response carries is kept.

The MyWhoosh adapter reads an account on the same terms, through the
undocumented API of MyWhoosh's own apps. MyWhoosh's terms forbid automated
access; connecting an account is that rider's own decision, and the page says so
beside the credentials. A sign-in there can affect the rider's other devices, so
it is the last resort:

- The session is stored and reused, and refreshed without a password when it is
  no longer accepted. The password is sent only when the refresh is refused too,
  and at most once a poll.
- **No sign-in ever asks MyWhoosh to sign another device out.** While one is
  signed in the check ends there, and the next scheduled one tries again.
- The service signs in as one device, whose random id is stored before its first
  use and kept until the account is removed: MyWhoosh has the rider approve each
  device by email, and an account holds only a few.
- After a refused sign-in, or one that waits for that approval, nothing is asked
  until the rider saves or asks for another check. The reason is read from the
  answer whatever its HTTP status, and a client error without one, except 429,
  counts as refused: which codes MyWhoosh uses is not documented, and a refusal
  taken for an outage would send the password again with every poll.

What each check came to is kept for the account page as one of six words:
`connected`, `refused`, `approval`, `busy` for another device being signed in,
`unreachable`, and `changed` for an answer this service does not understand. A
ride MyWhoosh lists before it has made the file is left for a later poll, for a
day at most. Its file is read from the signed S3 address MyWhoosh answers, and
from no other host. That file is a FIT file or a GPX file, told apart by its
first bytes. A GPX file carries no odometer, so each sample's distance is the
[spherical distance](measurement.md#spherical-distance) along the positions so
far; its temperature is a constant of the platform's and is left out, and so is
any figure no FIT file could hold. A GPX file without one power, heart-rate or
cadence reading counts as unreadable, so the head unit's copy of the ride stays.
MyWhoosh's ride id is text, so a ride is keyed by a number taken from that id's
SHA-256 digest.

A newly stored Zwift ride is also read for the name Zwift lists it under, the
stable hash of what it was and how much of it was completed, from the account's
single-activity response, and nothing else that response carries. That read's
own refusal is logged and skipped rather than failing the poll, since the
ride's listing is already stored by the time it is asked about.

A summary Wahoo rejects for that one activity alone — unauthorised, not found,
or not a summary at all — is skipped rather than allowed to stop the poll: the
activity is recorded as unreadable and the poll carries on to the next. A
skipped activity is not stored and never appears among a target's activities.
It is offered again after a day, then at intervals that double up to four weeks
and never stop, and a read that later succeeds stores it normally and forgets
the skip. A rate limit, a transport failure, a rejected refresh or any failure
the service does not recognise still stops the poll and skips nothing. A poll
that skipped something reports so, distinctly from one that did not.

Each stored activity's FIT file is then fetched from Wahoo's CDN — outside the
API request budget and without credentials — and decoded into per-sample rows:
position, altitude, distance, speed, grade, cadence, heart rate, power,
temperature, cumulative calories, the device's own cumulative ascent and
descent, and the power a structured workout prescribed for that record, with a
sensor the ride did not carry left absent rather than recorded as zero. The file's own session message and the zone tables beside it are kept
alongside those rows rather than in their place; a re-read refreshes them the
same way it refreshes the samples. One poll fills in a bounded number of
activities, newest first and under a wall-clock budget
([task-layer.md](task-layer.md)), because decoding and storing thousands of
samples per ride is the cost that bounds this rather than the request budget. A
file that does not decode, and one the CDN says is gone or forbidden, is
recorded as unreadable and never downloaded again; a file whose checksum failed
but which still reads is stored, with that fact kept beside it. Any other
download failure — a rate limit or an outage among them — stops the records
phase, marks nothing, and is retried by the next poll, so one outage never
condemns a day's rides. Nothing is deleted: a file downloaded again replaces
that activity's samples, whether downloaded because the ride was new or re-read
because the record schema grew a field since it was first stored.

Each stored ride is also attributed to the library route it was ridden on, from
its own track and the routes' stored geometry, at no upstream request. A ride is
that route when the two account for each other within forty metres of its line:
at least 92 per cent of the route's length lay under the ride, and at least 92
per cent of the ride's length lay on the route. The second half is what keeps a
day out that takes a short route in on its way from being recorded as a ride of
it. That share is fitted to the operator's own judgement over 89 decided rides,
swept across every share from 0.85 to 0.95. Routes over the same roads can still
both clear it, and the order below settles which is recorded. The share separates
a route ridden from one merely followed for most of its length, and the margin
below the whole is what a closure detour and a commute either side of the route
cost. Neither share alone
settles a route that doubles back along its own road, whose return leg lies
under a ride that only went out, so the route length credited may not exceed the
ride's own length beside that route by more than 15 per cent: riding a road
once covers it once.

Which way round the route was ridden does not decide the match — a loop ridden
anticlockwise is the same loop — but it is recorded beside it, because a route
ridden the other way is not the same ride: its climbs are its descents, and
anything comparing rides over one route must know which it is looking at.

It is read by following how far along the route each position falls and totting
up the advance. A route whose ends meet is measured around its length, so one
joined part way round reads like one started at its beginning; a route that does
not come back is measured as it runs, there being no wrap, and measuring one
would read a ride of its whole length as having gone nowhere. Around a route
that does come back, two positions in a row more than a quarter of it apart are
not read at all: what lies between them could as well have gone either way, and
wrapping them picks a direction rather than admitting it cannot tell. A ride
that advances less than half the route's length either way has no direction
rather than the sign the noise came to, which is the honest answer for a route
ridden out and back.

A ride matches at most one route, the one accounting for most of the ride. Where
a library holds two routes over the same roads no ride can separate them, and
the one recorded is settled by the coverage figures and then by the route's
identity, so the same library always yields the same answer.

What is stored is that route, the share of each the two had in common and the
direction, or an explicit no-match, which every stored ride carries one of once
the library holds a route at all: against a library that has never held one
nothing is recorded, there being no route to have ridden yet, and the rides wait
for one. A library emptied after the fact is the other case, its matches naming
routes that are gone, and those are removed. A match is measured
against where the library's routes run, so a route added, removed or moved has
every ride matched again by the next derivation, while renaming one leaves every
match alone; a ride whose samples are replaced loses its match with them. The
match and its direction are served on the activity, and a route serves the rides
one target rode on it with the direction of each, both scoped to the owning
subject exactly as the activities themselves are.

The same pass times each matched ride over its route's sustained climbs. The
climbs are the route's own, found from its stored geometry by the definition in
[measurement.md](measurement.md#sustained-climbs); what is stored per ride is
one row per climb it rode, carrying how long it took and the mean heart rate,
measured power and estimated power over the samples inside the climb. Measured
and estimated power sit apart and are never summed or ranked together. Nothing
about the climb itself is copied beside the attempt: where a climb runs and how
much it rises belongs to the route, is found again whenever it is read, and a
copy could only ever come to disagree with it.

A ride is timed over a climb only where it reached both ends of it, the way the
route stores it, within a tenth of the climb's own length or a hundred metres,
whichever is the smaller: a share rather than a fixed distance because the
shortest climb reported is itself only a hundred metres long. A ride that
turned back part way up made no attempt at that climb, and one that ran the route the other way round made none at any of them:
those climbs were its descents. Where a ride passes one climb twice, the first
pass is the attempt. Because the climbs follow the route's height, the library
digest a match is measured against now covers the height along each route as
well as its line: a route whose profile is redrawn owes its rides a fresh pass
exactly as one whose line moved does.

The same pass reads each ride's clock along its route: its own moving time
every hundred metres along it, stored on the match, so it is replaced,
deleted and cleared exactly as the match is. Only a ride that ran the route the
way it is stored has one. The prediction it is compared against is not stored
with it but read when the comparison is served, as the `aheadOfPrediction`
series of the ride, scoped exactly as the ride's other series are: a refit
changes the prediction without owing any ride a fresh pass.

A route serves its climbs in the order they are ridden, each with the caller's
own attempts at it, quickest first, scoped to the owning subject exactly as the
rides are. A route with no climbs, or one the caller has never ridden, is an
empty list rather than a missing page.

These summaries are also what the ride model is calibrated from. Once a week the
service refits the coefficient pair over every target's stored rides pooled
together — each ride's moving time against its distance and ascent — by a robust
regression, so one mis-recorded ride bends the result rather than setting it. A
ride shorter than a kilometre or briefer than a minute is not riding and is left
out, and so is one dated after the moment the fit runs.

A fit needs ten usable rides, and is refused below that or when the rides cannot
tell distance apart from climbing. A refused fit is not a failure of prediction:
the pair in force stays in force, and the service keeps predicting with it.
Fitting the same pair again stores nothing, so a cached prediction survives a
calibration that found no change.

What the service predicts and stores is the moving time; stopping is the rider's
own habit, so the browser turns that figure into a door-to-door window from one
allowance in seconds of stopping per moving hour, kept in that browser alone. No
endpoint accepts an allowance and nothing per-route is stored for it. The window
runs from the moving time plus the lower quartile's stopping to the moving time
plus the upper's, each quartile first scaled by the chosen allowance's ratio to
the median it came with, so the window keeps its measured shape wherever the
rider puts it.

The median and quartiles are the rider's own where their rides measure them —
the stopping habit `GET /v1/settings/rider` serves — and the page offers that
median as the allowance, which is the rider's to take or leave. Where they do
not, the seed values are the operator's measured stopping on the current-bike
corpus of 242 rides: a median of 266 s per moving hour, with quartiles at 114
and 493 s/h. The six-year corpus stops more (278 s/h) and is not used. A route
nothing has predicted shows no window rather than an error.

## Sync lifecycle and safety

The detailed state transitions and safety gates are defined in the
[sync lifecycle specification](sync-lifecycle.md).

The service attempts one sync shortly after a healthy startup and then hourly.
At most one sync may run at a time. It fetches the source inventory once, then
processes configured Wahoo targets serially so one account's failure does not stop
an attempted update of the rest. The overall run is failed if any target
fails.

No automatic run may delete more than five owned Wahoo routes from a target.
Before any deletion, the source inventory is checked against the last trusted
inventory. Authentication failure, malformed source data, an empty result after
a populated library, or a suspicious shrink stops deletion and raises an alert.
A normal small, authenticated source deletion is mirrored.

Source authentication and inventory safety take priority over making a deletion
immediate. A final-library deletion that would appear as an empty source requires
an explicit acknowledgement before it can delete Wahoo routes — except from the
local source, whose empty inventory is this service's own statement rather
than an upstream's, on the terms the sync lifecycle gives.

Every run records a terminal outcome. Pushover receives:

- a routine success, if the task declared one and it has not been switched off;
- the first success following any run that did not succeed — a failure, a
  blocked run, or a half left needing onboarding — as its own alert, so
  silencing routine successes still leaves the recovery; and
- the first failure notification immediately, followed by suppression of
  identical failures for six hours.

Notifications contain aggregate counts and a safe failure category only. They
contain no route names, tokens, credentials, or raw upstream errors.

## Go design

The concrete package boundaries, interface rules, manual composition root, and
delivery sequence are defined in the
[implementation architecture specification](implementation-architecture.md).

The implementation is package-oriented with manual wiring in the server
entrypoint. Packages own their own data types and expose narrow interfaces only
at consumer boundaries. There is no dependency-injection framework, shared
`interfaces` package, or global service locator.

The intended dependency direction is:

```mermaid
flowchart LR
    HTTP["HTTP API"] --> App["application / sync orchestration"]
    HTTP --> WebUI["embedded browser UI assets"]
    Scheduler["scheduler"] --> App
    App --> Source["VeloPlanner source adapter"]
    App --> Local["local plans and routing-engine adapter"]
    App --> Course["course and FIT encoder"]
    App --> Wahoo["Wahoo OAuth and route adapter"]
    App --> State["SQLite state adapter"]
    App --> Notify["Pushover adapter"]
    Config["static config and secret files"] --> HTTP
    Config --> App
    Config --> State
```

`application` defines the source, destination, state, and notification
interfaces it consumes. Adapters do not import each other. `cmd/domestique`
only loads configuration, constructs concrete adapters, starts the scheduler,
and performs graceful shutdown.

## Quality and delivery requirements

The concrete local quality gate, GitHub Actions, container hardening, and
published image contract is defined in the
[delivery specification](delivery.md).

Implementation must include a project-local Go toolchain declaration, focused
`golangci-lint` configuration, `prek` local checks, and GitHub Actions that run
the same essential validation. Normal tests use deterministic fakes for every
external service. A separately invoked sandbox acceptance check validates the
FIT/Wahoo contract and never receives production secrets through CI.

Docker images are published to GHCR from each default-branch change that alters
an input of the image, and deployed to the Pi by immutable digest. They are not
signed; the [delivery specification](delivery.md) states what stands in place of
a signature.

The macOS MVP may build locally from the checkout; its configuration and Docker
secret files remain outside Git.

## Acceptance criteria

- A deployment that has been configured with nothing but its listeners, its
  identity gate and its state starts, answers both probes, serves the settings
  page, and runs nothing until an operator has finished configuring it there.
- A credential entered on the settings page is stored encrypted and is never
  served back, in any form, to any caller.
- Any signed-in subject can self-service authorise their own Wahoo account
  through the session-gated OAuth flow, one target per subject.
- An hourly run mirrors every valid route of every configured source, published
  plans included, to every configured target as FIT.
- Edits preserve the route's `external_id`; source deletions remove only owned
  destination routes and respect the deletion guard.
- A rider who has entered their Wahoo email and password finds every route
  this service created carrying its own Wahoo route ID as `provider_id`, so an
  ELEMNT keeps each as its own route; a `provider_id` already set is never
  changed, and a failed or refused sign-in never fails a run.
- A failed source inventory cannot cause a destructive Wahoo deletion.
- Lost state cannot cause deletion of unknown Wahoo routes. Lost state does
  lose every plan, which exists nowhere upstream, and with it the ability to
  adopt or remove the local routes the targets still hold; the sync lifecycle
  states what a recovery may do about them.
- The service logs and notifications do not reveal secrets or route details.
- Every state-changing HTTP interaction additionally proves it came from this
  service's own browser UI, or presents an API token an admin created to make
  changes.
- Every HTTP interaction is identity-gated to an allowed subject, by a session
  this service issued from an ID token it verified itself, or by an API token
  an admin holding such a session created; a subject the
  tenant's Action does not admit reaches nothing, is told that the account is
  not allowed rather than that the service failed, and appears in no log.
  Which subject was refused is not shown: the refusal travels as a query
  parameter on the sign-in page's own address, which outlives the answer it
  was part of. Beyond OAuth, the only ones that change anything are the task
  triggers and their switches — an enrichment pass among them reworks stored
  routes without reading VeloPlanner or writing a Wahoo target — the reprocess
  request, which discards derived answers so they are worked out again, and
  the settings write, which changes how the service behaves next and nothing
  it holds about a route. Nothing on the surface edits an upstream route, in
  this service or at the source; the plan endpoints, admin-only, edit only the
  routes this service owns.
- The browser UI renders stored routes on a map, is reachable only by
  the configured identity, and offers no affordance for editing an upstream
  route; the planner it offers an admin edits plans and nothing else. The
  settings it does offer are the service's own runtime settings and this
  browser's display preferences, neither of which touches stored route data.
  Selecting a surface class or gradient band in its key only changes what the
  map and the chart emphasise. Searching the library does the same for the
  listing it already holds: it is decided in the browser, over the safe display
  names the inventory listing already carries, and it adds no query parameter or
  any other server-side query surface.
- The only outbound link the UI offers is to the public source repository, and
  following it discloses neither the origin nor anything about the route on
  screen.
- Route geometry is cached locally and rewritten only when a route's content
  hash changes.
- Losing the geometry cache degrades only the map view; it cannot affect sync
  safety or cause a destructive Wahoo operation.
- The codebase has reproducible local and GitHub validation before an image is
  published.
