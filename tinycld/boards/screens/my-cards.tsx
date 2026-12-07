import { and, eq, inArray, or } from '@tanstack/db'
import { useLiveQuery } from '@tanstack/react-db'
import { DocumentTitle } from '@tinycld/core/components/DocumentTitle'
import { EmptyState } from '@tinycld/core/components/EmptyState'
import { HelpIcon } from '@tinycld/core/components/help/HelpIcon'
import { ScreenHeader } from '@tinycld/core/components/ScreenHeader'
import { pressedA11y } from '@tinycld/core/lib/a11y-state'
import { useAuth } from '@tinycld/core/lib/auth'
import { useOrgHref } from '@tinycld/core/lib/org-routes'
import { useStore } from '@tinycld/core/lib/pocketbase'
import { type Shortcut, useRegisterShortcuts, useShortcutScope } from '@tinycld/core/lib/shortcuts'
import { useMyLiveQuery } from '@tinycld/core/lib/use-my-live-query'
import { PlainInput } from '@tinycld/core/ui/PlainInput'
import { useRouter } from 'expo-router'
import { materialize } from 'pbtsdb'
import { useMemo, useState } from 'react'
import { Pressable, SectionList, Text, View } from 'react-native'
import { CardRow } from '../components/table/CardRow'
import { useBoardLiveQuery } from '../hooks/useBoardLiveQuery'
import { useUserRows } from '../hooks/useUsers'
import { cardHref } from '../lib/board-route'
import {
    buildMyCardRows,
    groupMyCards,
    MY_CARDS_MODE_LABELS,
    type MyCardRow,
    type MyCardsGroup,
    type MyCardsGroupView,
    type MyCardsMode,
    myCardsQueryEnabled,
} from '../lib/my-cards'
import { useBoardsUIStore } from '../stores/boards-ui-store'

const MODES: MyCardsMode[] = ['assigned', 'reported', 'watching', 'all']

/**
 * Every card across every board the user belongs to, narrowed to theirs.
 *
 * `reported`, `watching` and `archived = false` are pushed into the query —
 * PocketBase can filter those server-side. `assigned` cannot: this
 * deployment's vendored PocketBase fork (`tinycld/third_party/pocketbase`)
 * makes plain `=` on a multi-relation column (`assignees`) an ALL-match
 * ("every element equals"), not any-match — `assignees = me` would require
 * `me` to be the only assignee on the card. Any-match needs `?=`, which
 * pbtsdb has no emitter for, so `assigned` still filters in JS via `isMine`
 * over every one of the caller's (unfiltered-by-mode) cards — see
 * `lib/my-cards.ts`'s `BuildMyCardsInput.rows` for the full trace.
 * The search box makes this the way to find a card by title on a phone,
 * where the command palette does not exist.
 *
 * Mode, grouping and the query text are `useState` on purpose: local,
 * synchronous, read by nothing else — the case the store is not for.
 */
export default function MyCardsScreen() {
    const [mode, setMode] = useState<MyCardsMode>('assigned')
    const [group, setGroup] = useState<MyCardsGroup>('board')
    const [text, setText] = useState('')
    const router = useRouter()
    const orgHref = useOrgHref()
    const { user } = useAuth({ throwIfAnon: false })
    const userId = user?.id ?? ''
    const showClosed = useBoardsUIStore(s => s.isMyCardsShowingClosed)
    const toggleShowClosed = useBoardsUIStore(s => s.toggleMyCardsShowClosed)

    const [
        cardsCollection,
        projectsCollection,
        listsCollection,
        labelsCollection,
        watchersCollection,
        epicsCollection,
        sprintsCollection,
    ] = useStore(
        'boards_cards',
        'boards_projects',
        'boards_lists',
        'boards_labels',
        'boards_card_watchers',
        'boards_epics',
        'boards_sprints'
    )

    // The caller's own watcher rows — the Watching tab's whole input. Read
    // first because the cards query below needs the resulting id set before
    // it can filter to them.
    const { data: watcherRows, isLoading: watchersLoading } = useMyLiveQuery(
        (query, { userId: me }) =>
            query
                .from({ watcher: watchersCollection })
                .where(({ watcher }) => eq(watcher.user, me)),
        { queryKey: ['boards.my-cards.watchers'] }
    )
    const watchedCardIds = useMemo(
        () => new Set((watcherRows ?? []).map(row => row.card)),
        [watcherRows]
    )

    // No board predicate beyond `mode`: every board collection's list rule is
    // "a member", so an otherwise-plain read is exactly the caller's boards,
    // sized by the server. `reported`/`watching` and the always-off `archived`
    // are pushed into the `where` — `assigned` cannot be, see the doc comment
    // above — so switching to Reported or Watching re-subscribes to a
    // narrower set instead of re-scanning everything; Assigned and All both
    // fetch the same unfiltered-by-mode set and let `buildMyCardRows` sort out
    // which. `watching` needs `watchedCardIds` first, so its query is null
    // (and therefore not sent) until the watcher rows have settled — and
    // stays null rather than sending an empty `inArray` when the caller is
    // watching nothing, which pbtsdb cannot compile to a valid filter.
    //
    // Board and list are relations (`materialize`), not joins. An inner join
    // makes the engine load every board and list first and push their ids
    // into the cards request as `project = a || project = b || …`; past ~200
    // boards that filter exceeds PocketBase's expression limit and the
    // request fails with a 400 (a blank screen). A relation keeps the cards
    // request to the conditions below, and looks board and list up by id.
    const { data: joined } = useLiveQuery({
        queryKey: ['boards.my-cards.cards', mode, userId, watchersLoading, watchedCardIds],
        query: query => {
            if (!myCardsQueryEnabled(mode, userId, watchersLoading, watchedCardIds)) return null
            return query
                .from({ card: cardsCollection })
                .where(({ card }) => {
                    const notArchived = eq(card.archived, false)
                    switch (mode) {
                        case 'assigned':
                        case 'all':
                            return notArchived
                        case 'reported':
                            // Falls back to the creator, the way `isMine`/toReporter
                            // do: a card whose reporter was never set reports to
                            // whoever created it.
                            return and(
                                notArchived,
                                or(
                                    eq(card.reporter, userId),
                                    and(eq(card.reporter, ''), eq(card.created_by, userId))
                                )
                            )
                        case 'watching':
                            return and(notArchived, inArray(card.id, [...watchedCardIds]))
                    }
                })
                .select(({ card }) => ({
                    card,
                    project: materialize(
                        query
                            .from({ project: projectsCollection })
                            .where(({ project }) => eq(project.id, card.project))
                            .findOne()
                    ),
                    list: materialize(
                        query
                            .from({ list: listsCollection })
                            .where(({ list }) => eq(list.id, card.list))
                            .findOne()
                    ),
                }))
        },
    })
    // A row resolves its own board's label, epic and sprint from these, the
    // same way the board tree does — unfiltered because every row across the
    // caller's boards may be needed to resolve some card's chip, tens of rows
    // at most (see the collection-load audit). `.select()` never shrinks what
    // crosses the wire (pbtsdb always fetches the full row; see useUsers.ts),
    // only the result shape callers are typed against. Labels and epics get
    // one, matching what toBoardLabel/toBoardEpic read; sprints does not —
    // toBoardSprint reads nearly every column, so a select there would add a
    // field list to keep in sync for almost no shape-narrowing benefit.
    const { data: labels } = useBoardLiveQuery(
        query =>
            query.from({ label: labelsCollection }).select(({ label }) => ({
                id: label.id,
                name: label.name,
                color: label.color,
            })),
        { queryKey: ['boards.my-cards.labels'] }
    )
    // Shares useUsers.ts's query exactly — TanStack DB folds it into the one
    // subscription useActiveBoard already holds for the whole boards session,
    // so this costs nothing extra and stays narrowed by the same `.select()`.
    const users = useUserRows()
    const { data: epics } = useBoardLiveQuery(
        query =>
            query.from({ epic: epicsCollection }).select(({ epic }) => ({
                id: epic.id,
                title: epic.title,
                color: epic.color,
                position: epic.position,
                archived: epic.archived,
                points_total: epic.points_total,
                points_done: epic.points_done,
            })),
        { queryKey: ['boards.my-cards.epics'] }
    )
    const { data: sprints } = useBoardLiveQuery(
        query => query.from({ sprint: sprintsCollection }),
        {
            queryKey: ['boards.my-cards.sprints'],
        }
    )

    const groups = useMemo(() => {
        const rows = buildMyCardRows({
            rows: joined ?? [],
            labels: labels ?? [],
            epics: epics ?? [],
            sprints: sprints ?? [],
            users: users ?? [],
            mode,
            userId,
            text,
            showClosed,
        })
        return groupMyCards(rows, group)
    }, [joined, labels, epics, sprints, users, mode, userId, text, group, showClosed])

    const openRow = (row: MyCardRow) => router.push(cardHref(orgHref, row.board, row.card))

    useMyCardsShortcuts(() => router.push(orgHref('boards')))

    return (
        <View className="flex-1 bg-background" testID="boards-my-cards">
            <DocumentTitle pkg="Boards" title="My cards" />
            <ScreenHeader>
                <View className="px-4 pt-3 pb-2 gap-2">
                    <View className="flex-row items-center gap-2">
                        <Text className="text-[17px] font-semibold tracking-tight text-foreground">
                            My cards
                        </Text>
                        <HelpIcon topic="boards:my-cards" />
                        <View className="flex-1" />
                        <ClosedToggle isShowing={showClosed} onToggle={toggleShowClosed} />
                        <GroupToggle group={group} onChange={setGroup} />
                    </View>
                    <View className="flex-row flex-wrap items-center gap-2">
                        <Segments mode={mode} onChange={setMode} />
                        <View className="flex-1 min-w-[160px] border border-border rounded-md px-2.5 py-1.5">
                            <PlainInput
                                value={text}
                                onChangeText={setText}
                                placeholder="Search cards"
                                accessibilityLabel="Search cards"
                                testID="boards-my-boards-search"
                                className="text-[13px] text-foreground"
                            />
                        </View>
                    </View>
                </View>
            </ScreenHeader>
            <Groups groups={groups} mode={mode} onOpen={openRow} />
        </View>
    )
}

function useMyCardsShortcuts(goToBoard: () => void) {
    const scopeOwner = useShortcutScope('list')
    const shortcuts = useMemo<Shortcut[]>(
        () => [
            {
                id: 'boards.myCards.board',
                keys: 'g b',
                scope: 'list',
                group: 'Boards',
                description: 'Go to the board',
                run: goToBoard,
            },
        ],
        [goToBoard]
    )
    useRegisterShortcuts(shortcuts, scopeOwner)
}

function Segments({
    mode,
    onChange,
}: {
    mode: MyCardsMode
    onChange: (mode: MyCardsMode) => void
}) {
    return (
        <View className="flex-row rounded-md border border-border overflow-hidden">
            {MODES.map((item, index) => (
                <Pressable
                    key={item}
                    accessibilityRole="button"
                    {...pressedA11y(mode === item)}
                    accessibilityLabel={MY_CARDS_MODE_LABELS[item]}
                    testID={`boards-my-boards-mode-${item}`}
                    onPress={() => onChange(item)}
                    className={`px-3 py-1.5 ${index > 0 ? 'border-l border-border' : ''} ${mode === item ? 'bg-foreground/10' : ''}`}
                >
                    <Text
                        className={`text-[12.5px] ${mode === item ? 'font-semibold text-foreground' : 'text-muted'}`}
                    >
                        {MY_CARDS_MODE_LABELS[item]}
                    </Text>
                </Pressable>
            ))}
        </View>
    )
}

const GROUP_LABELS: Record<MyCardsGroup, string> = {
    board: 'board',
    due: 'due date',
    sprint: 'sprint',
}

function GroupToggle({
    group,
    onChange,
}: {
    group: MyCardsGroup
    onChange: (group: MyCardsGroup) => void
}) {
    // A three-way cycle: board → due date → sprint → board.
    const next: MyCardsGroup = group === 'board' ? 'due' : group === 'due' ? 'sprint' : 'board'
    return (
        <Pressable
            accessibilityRole="button"
            accessibilityLabel={`Group by ${GROUP_LABELS[next]}`}
            testID="boards-my-boards-group"
            onPress={() => onChange(next)}
            className="px-2 py-1 rounded-md hover:bg-foreground/10"
        >
            <Text className="text-[12px] font-medium text-muted">
                Grouped by {GROUP_LABELS[group]}
            </Text>
        </Pressable>
    )
}

function ClosedToggle({ isShowing, onToggle }: { isShowing: boolean; onToggle: () => void }) {
    return (
        <Pressable
            accessibilityRole="button"
            {...pressedA11y(isShowing)}
            accessibilityLabel={isShowing ? 'Hide closed cards' : 'Show closed cards'}
            testID="boards-my-boards-closed"
            onPress={onToggle}
            className="px-2 py-1 rounded-md hover:bg-foreground/10"
        >
            <Text className="text-[12px] font-medium text-muted">
                {isShowing ? 'Hide closed' : 'Show closed'}
            </Text>
        </Pressable>
    )
}

function Groups({
    groups,
    mode,
    onOpen,
}: {
    groups: MyCardsGroupView[]
    mode: MyCardsMode
    onOpen: (row: MyCardRow) => void
}) {
    if (groups.length === 0) {
        return <EmptyState message={emptyMessage(mode)} />
    }
    return (
        <SectionList
            sections={groups.map(g => ({
                key: g.key,
                title: g.title,
                color: g.color,
                data: g.rows,
            }))}
            keyExtractor={row => row.card.id}
            stickySectionHeadersEnabled={false}
            renderSectionHeader={({ section }) => (
                <View className="flex-row items-center gap-2 px-4 pt-4 pb-1.5">
                    {section.color ? (
                        <View
                            className="w-2.5 h-2.5 rounded-[3px]"
                            style={{ backgroundColor: section.color }}
                        />
                    ) : null}
                    <Text className="text-[11px] font-bold uppercase tracking-wide text-muted">
                        {section.title}
                    </Text>
                </View>
            )}
            renderItem={({ item }) => (
                <CardRow
                    card={item.card}
                    listName={item.list.name}
                    listCategory={item.list.category}
                    board={item.board}
                    variant="stacked"
                    onPress={() => onOpen(item)}
                />
            )}
        />
    )
}

function emptyMessage(mode: MyCardsMode): string {
    switch (mode) {
        case 'assigned':
            return 'Nothing is assigned to you'
        case 'reported':
            return 'No cards report to you'
        case 'watching':
            return 'You are not watching any cards'
        case 'all':
            return 'No cards on your boards'
    }
}
