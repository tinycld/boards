import { eq } from '@tanstack/db'
import { DocumentTitle } from '@tinycld/core/components/DocumentTitle'
import { LoadingState } from '@tinycld/core/components/LoadingState'
import { useLandingRedirect } from '@tinycld/core/lib/landing-redirect'
import { appHref, useOrgHref } from '@tinycld/core/lib/org-routes'
import { useStore } from '@tinycld/core/lib/pocketbase'
import { type Href, useLocalSearchParams } from 'expo-router'
import { materialize } from 'pbtsdb'
import { useSyncExternalStore } from 'react'
import { View } from 'react-native'
import { BoardPicker } from '../components/BoardPicker'
import { NoBoards } from '../components/EmptyBoard'
import { resolveActiveProjectId, useBoardList } from '../hooks/useActiveBoard'
import { useBoardLiveQuery } from '../hooks/useBoardLiveQuery'
import { boardHref, boardSegment, paramString, peekHref } from '../lib/board-route'
import { formatCardKey, parseCardKey } from '../lib/card-key'
import { useBoardsUIStore } from '../stores/boards-ui-store'
import type { BoardsProjects } from '../types'

/**
 * The bare `/a/boards`: send the reader to a board.
 *
 * The board is in the URL now, so this route renders nothing of its own — it
 * redirects to the last board the reader had open (the persisted
 * `activeProjectId`), falling back to the first live one, and shows the
 * no-boards call-to-action only when there is nowhere to go. A press before
 * the redirect lands cancels it; the route then shows a board picker.
 *
 * A `?focused=` param is honoured on the way through. Core mints
 * `/a/boards?focused=<record>` for every package's mention notifications, and
 * every notification row already written carries that shape, so it has to
 * keep resolving even though boards no longer mints it.
 */
export default function BoardsIndex() {
    const params = useLocalSearchParams<{ focused?: string }>()
    const orgHref = useOrgHref()
    const { projects, archivedProjects, projectsLoading } = useBoardList()
    const activeProjectId = useBoardsUIStore(s => s.activeProjectId)
    const isHydrated = useStoreHydrated()
    const focusedLink = useFocusedLink(paramString(params.focused))
    const isLoading = projectsLoading || !isHydrated || focusedLink.isLoading

    // A replace, not a push: this route only passes the reader on, so it
    // leaves no history entry of its own. Back from the board returns to what
    // was on screen before — the board (and card) a search hit or a
    // notification was followed from, which stays beneath, parked.
    const projectId = resolveActiveProjectId(activeProjectId, projects, archivedProjects)
    const board = [...projects, ...archivedProjects].find(p => p.id === projectId)
    const target = focusedLink.href ?? (board ? boardHref(orgHref, boardSegment(board)) : null)
    const landing = useLandingRedirect(appHref('boards'), isLoading ? null : target)

    // The New board dialog is mounted once, by the boards layout, so it lives
    // on when this route redirects to a board with the dialog open.
    return (
        <View className="flex-1 bg-background" testID="boards-index">
            <DocumentTitle pkg="Boards" title="Boards" />
            <IndexBody
                isLoading={isLoading}
                hasTarget={target !== null}
                isCancelled={landing.isCancelled}
                projects={projects}
            />
        </View>
    )
}

interface IndexBodyProps {
    isLoading: boolean
    hasTarget: boolean
    /** A press cancelled the redirect, so the reader picks the board. */
    isCancelled: boolean
    projects: BoardsProjects[]
}

/**
 * A spinner while loading; nothing while the redirect to a board is under way;
 * the board picker when a press cancelled it; else the no-boards call-to-action.
 */
function IndexBody({ isLoading, hasTarget, isCancelled, projects }: IndexBodyProps) {
    if (isLoading) return <LoadingState />
    if (!hasTarget) return <NoBoards />
    if (isCancelled) return <BoardPicker projects={projects} />
    return null
}

/**
 * Whether the persisted store has been read back yet.
 *
 * Hydration is asynchronous, so the first render sees `activeProjectId` as
 * null. Redirecting on that would send every cold load to the FIRST board and
 * lose the one the reader actually had open — and unlike the old store-driven
 * screen, a redirect cannot quietly correct itself once the real value lands.
 */
function useStoreHydrated(): boolean {
    return useSyncExternalStore(
        onChange => useBoardsUIStore.persist.onFinishHydration(onChange),
        () => useBoardsUIStore.persist.hasHydrated()
    )
}

/**
 * Where a `?focused=<key|id>` link lands: the card peeked on its own board.
 *
 * A key names its board itself. A record id has to be looked up — as a query
 * rather than a `.get()`, so a cold load waits for the collection to sync
 * instead of dropping the card and landing on the last board.
 */
export function useFocusedLink(focused: string): { isLoading: boolean; href: Href | null } {
    const orgHref = useOrgHref()
    const [cardsCollection, projectsCollection] = useStore('boards_cards', 'boards_projects')
    const key = parseCardKey(focused)
    // A query with the board as a relation rather than `.get()`: both
    // collections sync on demand, so this is what fetches a row this client
    // has not loaded — the card by id, then its board by id. A relation, not
    // a join: a join pushes every board id into the card request, which past
    // ~200 boards exceeds PocketBase's filter limit.
    const { data: rows, isLoading } = useBoardLiveQuery(
        query => {
            if (!focused || key) return null
            return query
                .from({ card: cardsCollection })
                .where(({ card }) => eq(card.id, focused))
                .select(({ card }) => ({
                    card,
                    project: materialize(
                        query
                            .from({ project: projectsCollection })
                            .where(({ project }) => eq(project.id, card.project))
                            .findOne()
                    ),
                }))
        },
        { queryKey: ['boards.focused-link', focused] }
    )

    if (!focused) return { isLoading: false, href: null }
    if (key) {
        return {
            isLoading: false,
            href: peekHref(orgHref, key.slug, { key: formatCardKey(key.slug, key.number), id: '' }),
        }
    }
    if (isLoading) return { isLoading: true, href: null }
    const row = rows?.[0]
    if (!row) return { isLoading: false, href: null }
    // Every card has a board; until its row lands, keep waiting rather than
    // dropping the card and landing on the last board.
    if (!row.project) return { isLoading: true, href: null }
    const cardKey = formatCardKey(row.project.slug, row.card.number)
    return {
        isLoading: false,
        href: peekHref(orgHref, boardSegment(row.project), { key: cardKey, id: row.card.id }),
    }
}
