# On a phone

v8s works in a phone's browser, with no app to install. It is built for the jobs people do on a phone: is anything broken, what, since when, and can I do the one safe thing that fixes it. It is not a shrunken desktop, and it steers you to filtered views instead of giant tables.

A phone needs [hosted mode](/guide/hosted): the web app talks to a `v8s server` that does the watching. (`v8s serve` binds to loopback and is meant for the machine it runs on.)

## Open it

Browse to your v8s URL and sign in. v8s opens on **Problems**. The bottom bar has Problems, Clusters, Search, Starred, and More.

- **Pick clusters** with the group chips. One tap selects a group such as `production`. Protected clusters show a lock in the selector and keep their typed confirmations on a phone (a delete holds the button instead).
- **Read Problems.** Each card shows severity, the object, what is wrong, and its cluster, namespace and age. Tap a card for the evidence and quick actions. The family chips scroll sideways, and the button next to the search opens **View options**: show acknowledged problems, grouping, order, and class presets.
- **Acknowledge or snooze** a problem you have handled.
- **Search** for an object by name across the selected clusters.
- Tap an object for a full-screen detail page with status, conditions, events, and related objects. Tabs scroll sideways.

The server does the watching, so your phone's battery and data plan do not pay for it. Watches start when you open v8s and stop shortly after you close it, so a check-in starts cold. Budget for the first problems is about two seconds, and about six seconds for six clusters of 10k pods on 4G.

## What works on a phone

| Task                                            | On a phone                                                                                   |
| ----------------------------------------------- | -------------------------------------------------------------------------------------------- |
| Problems across clusters                        | The main use. Grouped by workload, severity filter, acknowledge, snooze                      |
| Choose clusters and groups                      | Yes. Group chips are the fast path                                                           |
| Search objects by name                          | Yes                                                                                          |
| Object detail: status, conditions, events       | Yes, full screen                                                                             |
| Logs                                            | Yes: tail, follow, search, with a 5,000-line buffer. Merged multi-pod logs are desktop-first |
| Flux status, suspend, resume, reconcile         | Yes. One-tap reconcile is the most common phone action                                       |
| Helm status, history, rollback                  | Yes. Rollback is hold-to-confirm                                                             |
| Scale, restart, delete a pod, trigger a CronJob | Yes, hold-to-confirm                                                                         |
| Cordon, uncordon                                | Yes                                                                                          |
| Drain                                           | Yes. The pre-flight summary is shown in full before you confirm                              |
| Security summaries                              | Yes, as summaries. Full CVE tables work but are desktop-first                                |
| Pod shell                                       | Works, with a simplified terminal and an accessory key row. Best on desktop                  |
| Edit YAML                                       | Reading is fine. Editing works but is not designed for a phone                               |
| Node shell                                      | Desktop only. Hidden on phones                                                               |
| Port-forward                                    | Desktop only                                                                                 |
| Dense multi-cluster tables                      | Works as cards, but steers you to filtered views                                             |
| Hubble service map, Flux graphs                 | Desktop only. The phone has the Drops and Hubble status views                                |
| Bulk actions across clusters                    | Desktop only. Too easy to fat-finger                                                         |

## Layout differences

- Below 900 px the sidebar gives way to the bottom bar: Problems, Clusters, Search, Starred and **More** (every resource type).
- On a short, wide screen (a phone on its side) the bar becomes a rail down the left edge, and lists drop their title line to leave room for rows.
- Below 640 px tables become fixed-height cards: name and status on the first line, cluster, namespace, and age under it, one key number on the right. Multi-select is long-press.
- Touch targets are at least 44 px.
- Filters stay out of the way: a list has its search, then one line with the namespace and node menus and the status chips (swipe it sideways), then the cards. The menus open as a bottom sheet. The log options are one line that scrolls sideways too.
- Destructive actions use hold-to-confirm or type-the-name, never a single tap.

## Foldables

v8s lays itself out by the size of the browser window, so a foldable needs no setting. On an iPhone Duo:

| How you hold it                | Safari's window | What you get                                               |
| ------------------------------ | --------------- | ---------------------------------------------------------- |
| Folded, upright                | 382 px wide     | The phone layout: cards and the bottom bar                 |
| Folded, sideways               | 594 × 368       | Cards, the navigation as a rail on the left, no title line |
| Open, upright                  | 669 px wide     | Tables with the bottom bar                                 |
| Open, sideways                 | 951 px wide     | The desktop layout with the sidebar                        |
| Open, two windows side by side | 385 px wide     | The phone layout in each window                            |

Folding, unfolding or turning the phone keeps what is open: the page, its filters, the object and its tab are in the URL.

Held half open like a book, the detail page takes the right half and the list keeps the left. Safari needs **Viewport Segments API** turned on for that (Settings → Apps → Safari → Advanced → Feature Flags) until Apple enables it by default.

## Keeping data use small

On a phone, v8s subscribes narrowly: a summary of problems (about 1 KB), a small window of rows (60 either side of the screen, fewer columns), and the object you have open. Updates arrive about once a second. With the Problems view open on a quiet cluster set it uses at most about 30 KB a minute, and nothing while the tab is hidden: after 30 seconds in the background it drops every subscription, and resuming costs one frame per view.

## Install it

v8s installs from the browser like an app: in Safari, **Share → Add to Home Screen**; in Chrome, **Install app** in the menu. It then opens full screen from its own icon.

After the first visit the app's own files are kept on the phone, so it opens at once, including with no signal. Without a connection it tells you it cannot reach the agent and offers **Retry**. No cluster data is kept on the phone: what you see always comes live from the server, and nothing is readable after you sign out.

## Not planned

Offline viewing of the last problems, and push notifications. v8s only evaluates problems while a client is open, so there is nothing to push from, and keeping cluster data on a phone would outlive your sign-in.
