# Mobile strategy: improve the web app, do not build a React Native app

**Decision: (A). Fix and finish the phone experience of the existing Vue web app, then make it an installable PWA. No React Native app.**

Date: 2026-12-20. Status: proposed, for review.

## Why, in five lines

- What is broken on the phone is **un-designed layout and one CSS bug**, not a platform limit. It was fixed in one small PR.
- The phone UI **already exists**: bottom navigation, 72 px cards, a ±60 row window, full-screen detail, hold-to-confirm.
- React Native could share the protocol types and little else. It would be a **second UI of about 70 components**, kept in sync forever.
- The two things people expect from "native" (push, and working without the app open) are blocked by **a server and identity decision**, not by the browser.
- Hosted v8s is **self-hosted on a private URL**. An app store build is a poor fit for that; a URL is a perfect fit.

## What the screenshot actually shows

Reproduced at 390 × 844 against the fake agent (`clusters=3,pods=6000,rbac=1`).

| Seen                            | Cause                                                                                                                                                                                                                                                        | Kind    |
| ------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------- |
| Tinted rows with only "Dismiss" | They are not problem cards. They are the "some checks are unavailable in _cluster_" notices, one per cluster. `ProblemsPage.vue` hid every `.grow` element below 640 px to drop a spacer in the header; the notice text used the same class, so it vanished. | CSS bug |
| The list is missing             | With one notice per cluster the header, filters and notices used 652 px of 844, leaving the list 136 px (less with browser chrome). The cards were there, under the fold.                                                                                    | Layout  |
| Filters fill 60 % of the screen | Severity, Presets, search, Acknowledged and chips each wrapped to their own row (348 px before the first card with no notices).                                                                                                                              | Layout  |
| Problem cards                   | Rendered correctly when visible, but showed no namespace and no message.                                                                                                                                                                                     | Content |

Nothing here is something a browser cannot do.

## Factors

| Factor              | Web app / PWA                                                                                                           | React Native                                                                                                                                      |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| Code reuse          | All of it: 72 components, 86 `src/lib` modules, stores, `@v8s/client`                                                   | `protocol.gen.ts` and the msgpack codec. Not the Vue components, not Pinia, not the CSS, and not the Data Worker as written (it is a Web Worker)  |
| Large lists         | Done: agent-side sort, filter and window; fixed-height virtual rows; budgets in CI (`perf/run.ts` has a mobile variant) | Rebuild on FlashList, re-tune, new perf suite                                                                                                     |
| Pod shell           | xterm.js with an accessory key row already (`TerminalView.vue`, `ShellPane.vue`)                                        | No native terminal emulator of that quality; the usual answer is xterm.js in a WebView                                                            |
| Logs, YAML          | Worker ring buffer and virtual rows; CodeMirror 6 (chosen because it works on mobile)                                   | Rebuild the log view; CodeMirror in a WebView                                                                                                     |
| Streams             | One WebSocket in a worker, state-based resync, subscriptions dropped 30 s after the tab hides                           | Same socket. Background sockets are killed by iOS either way                                                                                      |
| Hosted auth         | Works today: OIDC at the server, `__Host-` cookie, IdP tokens only in server memory (`docs/auth.md`)                    | New: system-browser PKCE flow, token or cookie storage in the keychain, a server bearer mode, deep links. More attack surface for the same result |
| Cluster credentials | Never on the device                                                                                                     | Should also never be on the device, so no gain                                                                                                    |
| Push                | Web push works on Android and on iOS 16.4+ once installed to the home screen                                            | APNs / FCM. Needs a vendor account and a relay that every self-hoster's server must reach                                                         |
| Offline             | Service-worker shell plus last Problems snapshot (already designed in `docs/packaging.md`)                              | Same snapshot, more code                                                                                                                          |
| Install             | Open a URL; "Add to Home Screen" (`manifest.json` and icons are already shipped)                                        | App Store and Play review, signing, a paid account, release lag on every fix                                                                      |
| Upkeep              | One UI                                                                                                                  | Two UIs, two release trains, feature drift                                                                                                        |

### Push is a server question

`docs/architecture.md` decides that nothing stays connected while no client is open, and `docs/auth.md` keeps IdP tokens in server memory for the session only. So today there is nothing running that could notice a new problem at 3 am.

Push needs, on either platform:

1. A background evaluator in `v8s server` that watches without a client.
2. A credential for it that outlives the session (a service identity, or opt-in stored refresh tokens).
3. Per-user subscriptions and rules (severity, clusters, quiet hours), with the per-user authorization mask applied.

That is a product and security decision. Once it is made, web push is a small addition (VAPID keys, a subscription table, a service worker) and needs no third party. Native push would add a relay service on top of the same work.

## What would change this decision

Revisit React Native (or a thin native shell around the web app) only if one of these becomes a hard requirement:

- Push to iPhones that cannot or will not install to the home screen.
- Lock-screen widgets, Live Activities or watch complications.
- A managed-device (MDM) distribution mandate.

A thin shell (Capacitor-style, the same Vue build inside) would cover the first and third at a fraction of the cost and should be tried before React Native.

## Out of scope

- A React Native or other native app.
- Background problem evaluation and push (needs its own decision, above).
- Node shell, port-forward, service map and Flux graphs on phones (already desktop-only by design).
- Redesigning the desktop layout.

## Plan

Small PRs, in order. Each is checked at 390 px against the fake agent and must leave the desktop untouched.

1. **Problems on a phone** (this PR). Notice text restored and folded into one line; title, count and severity on one row; search plus one options button; chips in one scrolling row; grouping, order, presets and acknowledged in a bottom sheet; cards show namespace and message. First card moves from 348 px to 216 px (652 px to 280 px with notices).
2. **Resource lists.** The same treatment for `ResourcePage.vue`: Pods spends four rows (filter, namespace and node menus, two rows of status chips) before the first card.
3. **Detail page.** Check every tab at 390 px: tab strip, action menu, Logs toolbar, shell key row above the soft keyboard (`visualViewport`), YAML read mode.
4. **Flux and Helm actions.** One-thumb suspend, resume, reconcile, rollback from the list card and the detail header.
5. **Cluster selector.** Group chips first, a full-height sheet instead of a popover, no desktop hints.
6. **Phone e2e and perf gates.** Extend the 390 px steps in `e2e/run.ts` (first-card position, 44 px targets) and run the mobile perf variant on pull requests.
7. **Installable PWA** (P5 as already planned): service worker shell, offline Problems snapshot, update toast, iOS standalone safe areas.
8. **Decide push.** Write the background-evaluation design and its security review; build web push if approved.

## References

- `packages/ui/src/pages/ProblemsPage.vue`, `components/ProblemsList.vue`, `components/ProblemsChips.vue`, `components/BottomNav.vue`
- `packages/ui/src/lib/viewport.ts` (`isPhone`, row height, window size)
- `packages/ui/public/manifest.json`, `packages/ui/index.html` (`viewport-fit=cover`)
- [Packaging: mobile web and PWA](../packaging.md), [Authentication](../auth.md), [Performance](../performance.md), [On a phone](../guide/mobile.md)
