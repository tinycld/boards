const manifest = {
    name: 'Boards',
    slug: 'boards',
    version: '0.5.3',
    description: 'Kanban boards for tracking work across lists.',
    routes: { directory: 'screens' },
    // Share links open at /p/boards/<token>, outside the workspace shell
    // and with no auth gate. The board renders through the ordinary queries —
    // the token satisfies the access rules — so this is a route, not a second
    // implementation. Needs the matching `./public-screens/*` entry in
    // package.json exports, or the generator warns and skips it silently.
    publicRoutes: { directory: 'public-screens' },
    nav: {
        label: 'Boards',
        icon: 'square-kanban',
        order: 25,
        shortcut: 'b',
    },
    sidebar: { component: 'sidebar' },
    accountSettings: [{ slug: 'github', label: 'GitHub', component: 'settings/github' }],
    help: { directory: 'help' },
    notifications: { events: 'notify-events' },
    // The server notifications this package sends (the Type each notify call
    // in server/ passes). Settings → Notifications shows a switch for each, and
    // the server skips a type the user turned off.
    notificationTypes: [
        { type: 'boards_mention', label: 'Mentions on a card' },
        { type: 'boards_assigned', label: 'Cards assigned to you' },
        { type: 'boards_reply', label: 'Replies to your comments' },
        { type: 'boards_reaction', label: 'Reactions to your comments' },
        { type: 'boards_watched', label: 'Changes to cards you watch' },
        { type: 'boards_due', label: 'Due-date reminders' },
        { type: 'boards_sprint', label: 'Sprint starts and completes' },
    ],
    tests: { directory: 'tests' },
    // Boards is searchable through core's federated /api/search, which reads the
    // Go source defined in server/search.go (registered from server/register.go
    // via search.RegisterSources) — there is no per-package search
    // route to name here. `adapter` supplies the client-side selection handler
    // the palette calls when a cards row is chosen.
    search: { adapter: 'search-adapter' },
    // Due dates appear on the calendar as read-only all-day items. The
    // calendar package hosts the source (it mounts the hook and renders the
    // sidebar toggle); when calendar is absent the entry is silently inactive,
    // so the lean-shell guarantee holds without a hard import in either
    // direction — the shared contract is core's, not calendar's.
    eventSources: [
        {
            target: 'calendar',
            id: 'boards-due',
            label: 'Card due dates',
            module: 'calendar-source',
            color: 'graphite',
        },
        // Sprint starts and ends, as a source of their own so a planner can
        // switch deadlines and sprint boundaries independently.
        {
            target: 'calendar',
            id: 'boards-sprints',
            label: 'Sprint dates',
            module: 'calendar-sprint-source',
            color: 'graphite',
        },
    ],
    migrations: { directory: 'pb-migrations' },
    // Card attachments count against the org's storage ceiling. `size` is
    // written by the client on upload — PocketBase keeps no size of its own
    // for a file field, so an unwritten column would make cards invisible to
    // the storage screen while still consuming disk.
    quota: [{ collection: 'boards_attachments', sizeField: 'size', ownerField: 'uploaded_by' }],
    // Boards is rule-first: every authorization decision lives in the access
    // rules the migrations ship, because those rules are the whole story for
    // any caller that does not pass through a hook — a Go guard adds to them
    // and never substitutes for them. This module exists for the things a rule
    // genuinely cannot do: prove those rules against the real engine
    // (server/*_rls_test.go), own server-side columns (card numbers, counters,
    // rollups), run the realtime board room, serve the bespoke HTTP routes
    // (card move, sprints, import/export, share links), run the automation
    // handlers, GitHub webhook and background sweeps, and offboard a leaver.
    // server/register.go lists them all.
    server: { package: 'server', module: 'tinycld.org/packages/boards' },
    // `tinycld boards ...` commands, compiled into the per-org CLI binary by
    // gen-cli.ts. Cobra is the source of truth for the command list and --help.
    //
    // The scopes are asymmetric on purpose. boards:write covers board CONTENT;
    // the sharing surface (boards_project_members, boards_share_links) is
    // registered READ-ONLY in server/oauth_scopes.go, so there are
    // deliberately no `boards share` commands — adding one means widening that
    // grant first, which is a security decision rather than a CLI one.
    cli: {
        package: 'cli',
        module: 'tinycld.org/packages/boards/cli',
    },
    collections: { register: 'collections', types: 'types' },
    // Cards are a forms host: `forms` is the data the generator reads in Node
    // (server/form_hosts.json), `forms-ui` the components the form
    // renderer mounts. Settings → Forms lists "Card" under Boards.
    forms: { hosts: 'forms', ui: 'forms-ui' },
    // Trigger + action catalog for workflow rules. The Go side
    // (server/automation.go) resolves owners through board membership and
    // gates card-completed to a list marked done.
    automation: { definitions: 'automation' },
    seed: { script: 'seed' },
    // Without this, `useReportIssue` returns null and the Help menu's "Report
    // an issue" item is gated off entirely — boards was the only member missing
    // it, so the affordance simply did not exist here.
    repository: { url: 'https://github.com/tinycld/boards' },
    peerVersions: { '@tinycld/core': '>=0.13.0 <0.14.0' },
}

export default manifest
