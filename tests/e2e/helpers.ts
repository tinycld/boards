import type { Locator, Page } from '@playwright/test'
import { expect, test } from '@playwright/test'
import { pressDocumentEnd } from './editor-helpers'

/**
 * Type `text` at the very end of a collaborative editor inside `surface`.
 *
 * Gated on the editor being BOUND and EDITABLE: `data-collab-ready` is set on
 * an instance built with the shared document, and `contenteditable` is
 * ProseMirror's own word on whether it takes input. Typing before both hold
 * sends keys to a surface that drops them, which is what the retry loops this
 * replaced were papering over. Moving to the end first keeps the typed text
 * contiguous whatever the click landed on.
 */
export async function typeIntoCollab(page: Page, surface: Locator, text: string) {
    const editor = surface.locator('.ProseMirror[data-collab-ready="true"][contenteditable="true"]')
    await expect(editor).toBeVisible()
    await editor.click()
    await pressDocumentEnd(page)
    await page.keyboard.type(text)
}

/**
 * The text of a collaborative surface: its editor when one is open, else
 * whatever `surface` renders in its place.
 *
 * Collaborator carets are removed first. The caret extension injects each
 * remote user's NAME into the document as a widget, so raw text would read
 * "Confirmed." split around "Test User" and every assertion would depend on who
 * else happens to be connected.
 */
export async function collabText(surface: Locator): Promise<string> {
    return surface.first().evaluate(element => {
        const root = element.querySelector('.ProseMirror') ?? element
        const clone = root.cloneNode(true) as HTMLElement
        for (const caret of clone.querySelectorAll(
            '[class*="collaboration-carets"], [class*="collaboration-cursor"]'
        )) {
            caret.remove()
        }
        return clone.textContent ?? ''
    })
}

/**
 * Wait for a collaborative surface to contain `text`. Edits arrive over a
 * WebSocket, so this polls the read rather than asserting once.
 */
export async function expectCollabText(surface: Locator, text: string, timeout = 15_000) {
    await expect.poll(() => collabText(surface), { timeout }).toContain(text)
}

/**
 * A suffix no concurrently running test shares.
 *
 * `Date.now()` alone is not unique: under `--repeat-each`, two workers start
 * the same test in the same millisecond and mint the same board name, and so
 * the same key, which the database rejects as a duplicate. The worker index
 * separates the copies that run at the same time; the clock separates the ones
 * one worker runs in turn.
 */
export function uniqueStamp(): string {
    return `${Date.now()}-${test.info().workerIndex}`
}

let lastSlugTime = 0

/**
 * A board key: `prefix` plus the clock and the worker index in base 36, cut to
 * the ten characters a slug may carry.
 *
 * Keys are globally unique and every spec shares one database per run. A
 * decimal modulus of the clock kept only its last few digits — the millisecond
 * within the second — so two boards one worker made in the same run collided
 * one time in a thousand (one in a hundred at `% 10000`) and the dialog refused
 * the second as a duplicate. Base 36 keeps enough of the clock that a repeat
 * needs two boards exactly one wrap (ten minutes for a five-letter prefix)
 * apart, and the counter keeps two calls in the same millisecond apart.
 */
export function uniqueSlug(prefix: string): string {
    lastSlugTime = Math.max(Date.now(), lastSlugTime + 1)
    const width = 10 - prefix.length
    const n = (lastSlugTime * 100 + test.info().workerIndex) % 36 ** width
    return `${prefix}${n.toString(36).toUpperCase()}`
}

/**
 * A board key that no other spec will pick.
 *
 * Board names in these specs already carry a per-test suffix to keep runs
 * independent; this folds the whole name into ten uppercase alphanumerics so
 * that uniqueness carries over to the key, which the database enforces
 * globally.
 */
export function uniqueBoardKey(name: string): string {
    let hash = 0
    for (let i = 0; i < name.length; i++) {
        hash = (hash * 31 + name.charCodeAt(i)) >>> 0
    }
    return `B${hash.toString(36).toUpperCase()}`.slice(0, 10)
}

/**
 * Hold every `method` request to `url` until the returned `release` is called.
 *
 * This is how a spec sees the window between an optimistic write and the
 * server's answer. That window is a few milliseconds on a laptop and up to a
 * second on a loaded CI runner, so a bug inside it shows only in CI. Holding
 * the request opens the window on demand with no timer, and the spec then acts
 * inside it on purpose. Requests made after the release pass straight through.
 */
export async function holdRequests(
    page: Page,
    method: string,
    url: string | RegExp
): Promise<() => void> {
    let release = () => {}
    const released = new Promise<void>(resolve => {
        release = resolve
    })
    await page.route(url, async route => {
        if (route.request().method() !== method) return route.fallback()
        await released
        await route.continue()
    })
    return release
}

/**
 * A card's create request — what `holdRequests` holds to keep a card unsaved.
 * A card and its checklist are created in one batch request (useCreateCard).
 */
export const CARD_CREATE = '**/api/batch'

/** A card's update request. */
export const CARD_UPDATE = '**/api/collections/boards_cards/records/*'

/** The card face for a title, anywhere on the board. */
export function boardCard(page: Page, title: string): Locator {
    return page
        .getByTestId(/^board-card-/)
        .filter({ hasText: title })
        .first()
}

/**
 * Open a board from the cards sidebar, gated on `cardTitle` actually
 * rendering. `.first()` because the name also renders in the board header
 * once active.
 *
 * ALWAYS open a board by name on the collaborator's page: that account is a
 * shared fixture that accumulates memberships across the run, so whichever
 * board the cards screen restores on entry is not necessarily this spec's.
 */
export async function openBoard(page: Page, name: string, cardTitle: string) {
    // Scoped to the SIDEBAR. A board's name renders in the board header too, so
    // an unscoped `getByText(name)` matches twice as soon as any board is open
    // — and `.first()` merely picked whichever the DOM happened to order first,
    // which is the header when the board is already showing.
    await page.getByTestId('package-sidebar-mounted').getByText(name, { exact: true }).click()
    await expect(boardCard(page, cardTitle)).toBeVisible()
}

/**
 * The surface an open card is presented on. `peek` is the default and what
 * every spec that does not say otherwise gets.
 */
export type CardSurfaceMode = 'peek' | 'modal'

const CARD_SURFACE_TESTID: Record<CardSurfaceMode, string> = {
    peek: 'boards-card-peek',
    modal: 'boards-card-modal',
}

/** The open card's container, whichever surface it opened on. */
export function cardSurface(page: Page, mode: CardSurfaceMode = 'peek'): Locator {
    return page.getByTestId(CARD_SURFACE_TESTID[mode])
}

/** Open a card and wait for its body — the click alone proves nothing
 *  about the detail having mounted.
 *
 *  The heading is looked for inside the card's surface: a screen visited
 *  earlier can stay mounted behind the board (the forms builder's canvas has a
 *  "Description" cell of its own), and a page-wide match would find it too. */
export async function openCard(page: Page, title: string, mode: CardSurfaceMode = 'peek') {
    await boardCard(page, title).click()
    await expect(cardSurface(page, mode)).toBeVisible()
    await expect(cardSurface(page, mode).getByText('Description', { exact: true })).toBeVisible()
}

/** The URL of card `number` peeked on board `key`: /a/boards/KEY/KEY-n. */
export function peekUrl(key: string, number: number) {
    return new RegExp(`/a/boards/${key}/${key}-${number}$`)
}

/** The URL of card `number`'s full page: /a/boards/KEY/n. */
export function pageUrl(key: string, number: number) {
    return new RegExp(`/a/boards/${key}/${number}$`)
}

export async function expectPeekUrl(page: Page, key: string, number = 1) {
    await expect(page).toHaveURL(peekUrl(key, number))
}

/**
 * Close the open card and WAIT for its surface to be gone.
 *
 * Clicks the Close button rather than pressing Escape. Escape is registered as
 * a `scope: 'modal'` shortcut, so while any ProseMirror surface in the peek
 * holds focus (description, comment composer) the editor consumes it and the
 * surface stays open — covering the board header and the Share button behind
 * it. The button does not depend on where focus happens to be.
 *
 * Closing matters beyond navigation: it ends the collaborative editing session
 * and flushes the description to the stored field.
 */
export async function closeCardPeek(page: Page, mode: CardSurfaceMode = 'peek') {
    await page.getByRole('button', { name: 'Close' }).click()
    await expect(cardSurface(page, mode)).toHaveCount(0)
}

/**
 * File `title` as a sub-task of `parentTitle` through the parent's peek, and
 * close the peek again.
 *
 * The section is opt-in: on a card with NO sub-tasks yet it is collapsed
 * behind its chip, and revealing it opens the composer in the same click. A
 * card that already has one keeps the section open, so the in-section
 * composer button is the one to press. This helper files both the first
 * sub-task and the second.
 */
export async function addSubtask(page: Page, parentTitle: string, title: string) {
    await openCard(page, parentTitle)
    const peek = cardSurface(page)
    const inSection = peek.getByRole('button', { name: 'Add sub-task' })
    const chip = peek.getByTestId('boards-section-chips').getByRole('button', {
        name: 'Sub-tasks',
    })
    await (await sectionControl(inSection, chip)).click()
    await peek.getByPlaceholder('What needs doing?').fill(title)
    await page.keyboard.press('Enter')
    // The row is what proves the card exists, not the composer clearing.
    await expect(peek.getByTestId('boards-subtask-row').filter({ hasText: title })).toBeVisible()
    await closeCardPeek(page)
}

/**
 * Share `boardName` with `email` at `role`, through the real dialog.
 *
 * One implementation for every spec that needs "the collaborator is on this
 * board" as SETUP. The dialog's own behavior (roster, role changes, the
 * last-owner lock) is board-sharing.spec.ts's subject, which drives the dialog
 * inline on purpose. Each step is gated on the UI state it produces, ending
 * with the dialog fully dismissed — its backdrop swallows clicks on the shell
 * behind it, so returning with it half-open wedges the caller's next click.
 *
 * ORDER MATTERS: share FIRST, sign the collaborator in AFTER. Granting a
 * membership makes an EXISTING boards_projects row newly visible, and
 * PocketBase realtime only emits events for records that change — the project
 * row didn't — so a session whose cards screen synced before the grant is
 * never told the board exists. Locally that session's cards screen usually
 * mounts after the share (the post-login redirect lands on whichever package
 * sorts first in a full workspace); on CI's single-package assembly cards IS
 * the landing package, the sync always predates the grant, and every
 * board-by-name open times out — which is how CI proved the ordering. Signing
 * in after the share is also the flow being modelled: an invited person
 * opening the app, not a live grant appearing mid-session (a real product gap,
 * tracked separately).
 */
export async function shareBoard(
    page: Page,
    boardName: string,
    email: string,
    role: 'Editor' | 'Viewer' | 'Commentor'
) {
    await page.getByRole('button', { name: 'Share board' }).click()
    await expect(page.getByText(`Share “${boardName}”`)).toBeVisible()
    await page.getByRole('button', { name: 'Add people' }).click()
    await page.getByRole('button', { name: new RegExp(`^${role} — `) }).click()
    await page.getByPlaceholder('Search by name or email').fill(email)
    await expect(page.getByText(email)).toBeVisible()
    await page.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(page.getByPlaceholder('Search by name or email')).not.toBeVisible()
    await page.getByRole('button', { name: 'Done', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Done', exact: true })).toHaveCount(0)
}

/**
 * A column's draggable header title.
 *
 * Anchored on the header Pressable's accessibility label (`BoardColumn.tsx`),
 * NOT on a bare page-wide `getByText(name)`. The text match was wrong in a way
 * that only showed up under parallel load: a list name is not unique on the
 * page — it also appears in the card peek's ListStepper, the move-to-list menu
 * and the column-actions menu — so `.first()` could resolve to a chrome node
 * that satisfies `waitFor({ state: 'visible' })` while measuring zero-area,
 * which is what surfaced as "locator has no bounding box (not visible?)" out of
 * `centerOf`. The label is stamped only by the real header, so there is exactly
 * one match and it is the element the drag helpers mean to grab.
 */
export function columnHeader(page: Page, name: string): Locator {
    return page.getByLabel(`${name} list — double tap to collapse`)
}

/**
 * Create a board through the NewBoardDialog and wait for its three default
 * lists to render. Boards are cheap and per-test names keep specs
 * independent of each other's leftovers.
 *
 * `key` is passed explicitly rather than left to the dialog's auto-derivation.
 * Board keys are globally unique, and two specs whose names derive the same
 * initials — "Board one" and "Bug order" both give BO — would collide on
 * whichever ran second, failing a test for a reason that has nothing to do with
 * what it was asserting. Callers that care about the key pass their own;
 * everyone else gets one derived from the (already per-test) name.
 *
 * Gated on the header naming the NEW board before the lists are checked. The
 * dialog opens over the board already on screen, and every board starts with
 * the same three lists, so the headers alone are satisfied by the PREVIOUS
 * board while the insert is still in flight. A keystroke sent then reaches no
 * board at all: in CI `n` fell into the new board's loading gap and the Enter
 * after it re-opened "+ New board", which held the focus. Not the URL: it
 * changes when the router accepts the navigation, before the screen commits.
 * The "Add card" footer renders only once the role has resolved to an editor,
 * which is also what registers the board's editing shortcuts.
 */
export async function createBoard(page: Page, name: string, key?: string) {
    await page.getByText('+ New board', { exact: true }).click()
    await page.getByPlaceholder('Product launch').fill(name)
    await page.getByTestId('slug').fill(key ?? uniqueBoardKey(name))
    await page.getByText('Create board', { exact: true }).click()
    await expect(page.getByTestId('boards-board-name').filter({ visible: true })).toHaveText(name)
    await expect(
        page.getByText('Add card', { exact: true }).filter({ visible: true }).first()
    ).toBeVisible()
    await expect(columnHeader(page, 'To do')).toBeVisible()
    await expect(columnHeader(page, 'Doing')).toBeVisible()
    await expect(columnHeader(page, 'Done')).toBeVisible()
}

/** Add a card via a column's composer. Enter keeps the composer open, so
 *  Escape closes it after. `columnIndex` picks which "Add card" button.
 *
 *  Gated on FOCUS, not on elapsed time. The composer autoFocuses, and a
 *  keystroke arriving before that lands goes to the board's global shortcuts
 *  instead ('n' re-opens a composer, the rest vanish) — so the card is never
 *  created. `toBeFocused` is that precondition stated directly; `fill` then
 *  sets the value in one step rather than racing per-keystroke. */
export async function addCard(page: Page, columnIndex: number, title: string) {
    const input = page.getByPlaceholder('What needs doing?')
    await page.getByText('Add card', { exact: true }).nth(columnIndex).click()
    await expect(input).toBeFocused()
    await input.fill(title)
    await expect(input).toHaveValue(title)
    await page.keyboard.press('Enter')
    await expect(boardCard(page, title)).toBeVisible()
    await page.keyboard.press('Escape')
}

/**
 * Activate a Drax drag on `source` and leave the pointer held. Drax keys
 * activation off a CONTINUOUS stream of pointer moves past its touch-slop —
 * a one-shot dragTo() is silently dropped. Under CPU contention a whole
 * press→move burst can be starved, so if the live-drag marker hasn't
 * mounted we fully release and re-press (what a user does when a grab
 * doesn't take). `boards-drag-active` is the deterministic "drag is live"
 * signal (mounted by BoardCanvas for card AND column drags).
 *
 * No dwell between the press and the slop moves. There used to be a 60ms
 * sleep there simulating a human hand, but the marker below is the real
 * signal and the retry already covers a starved burst — 24/24 across
 * --repeat-each=3 without it.
 */
export async function activateDrag(page: Page, start: { x: number; y: number }) {
    const active = page.getByTestId('boards-drag-active')
    await expect(async () => {
        if ((await active.count()) === 0) {
            await page.mouse.up().catch(() => {})
            await page.mouse.move(start.x, start.y)
            await page.mouse.down()
            for (let px = 4; px <= 32; px += 4) {
                await page.mouse.move(start.x + px, start.y + px)
            }
        }
        await expect(active).toHaveCount(1)
    }).toPass()
}

/** Step the held pointer to a position so Drax re-runs its hit-test along
 *  the way; a single jump can arrive without ever flagging the target. */
export async function travelTo(
    page: Page,
    start: { x: number; y: number },
    end: { x: number; y: number }
) {
    const STEPS = 12
    for (let i = 1; i <= STEPS; i++) {
        await page.mouse.move(
            start.x + ((end.x - start.x) * i) / STEPS,
            start.y + ((end.y - start.y) * i) / STEPS
        )
    }
}

export async function centerOf(locator: Locator): Promise<{ x: number; y: number }> {
    // Wait before measuring: `boundingBox()` is null for an element that is
    // attached but not yet laid out, and every drag helper starts here — so a
    // bare read makes all of them load-sensitive rather than just one.
    await locator.waitFor({ state: 'visible' })
    const box = await locator.boundingBox()
    if (!box) throw new Error('locator has no bounding box (not visible?)')
    return { x: box.x + box.width / 2, y: box.y + box.height / 2 }
}

interface Box {
    x: number
    y: number
    width: number
    height: number
}

/**
 * Measure a box only once it has held still across two consecutive samples.
 *
 * Entry and shift animations are transforms, and on web a transform IS part of
 * `boundingBox()` — so two identical reads a beat apart are the observable
 * form of "this element has finished settling". The gate matters because
 * Drax's slot math runs against origins captured at drag start and DELIBERATELY
 * frozen for the drag's whole life (SortableItem's onMeasure guard: a mid-drag
 * re-measure would store shift-corrupted origins). Grab against mid-animation
 * geometry and the drag aims at coordinates nothing occupies — and no amount
 * of pointer movement can recover it, because the origins can never refresh.
 */
export async function stableBoxOf(locator: Locator): Promise<Box> {
    await locator.waitFor({ state: 'visible' })
    let previous = await locator.boundingBox()
    await expect(async () => {
        await new Promise(resolve => setTimeout(resolve, 90))
        const current = await locator.boundingBox()
        const stable =
            !!previous &&
            !!current &&
            Math.abs(current.x - previous.x) < 0.5 &&
            Math.abs(current.y - previous.y) < 0.5
        previous = current
        expect(stable).toBe(true)
    }).toPass({ timeout: 5_000 })
    if (!previous) throw new Error('locator has no bounding box (not visible?)')
    return previous
}

/**
 * Abort a held drag WITHOUT committing anything: walk the pointer back to the
 * grab point and release there. Drax commits the last slot its drag-over
 * processing computed, and at the origin that is the dragged item's own slot —
 * a no-op. (A wedged drag whose drag-overs never processed commits its start
 * slot from anywhere, which is the same no-op; the walk home covers the case
 * where processing was merely lagging.)
 */
async function cancelDrag(
    page: Page,
    from: { x: number; y: number },
    home: { x: number; y: number }
) {
    await travelTo(page, from, home)
    await page.mouse.up().catch(() => {})
    await expect(page.getByTestId('boards-drag-active')).toHaveCount(0)
}

/**
 * Drag a card onto another column, releasing only after that column
 * reports receiving (`boards-column-receiving` mounts while a foreign card
 * hovers it — releasing earlier is the drop-misses flake).
 *
 * The whole gesture retries when receiving never registers, for the same
 * reason dragCardBelow's does: a drag started against frozen bad geometry can
 * never recover through pointer movement alone. The abort walks home and
 * releases at the grab point, committing nothing.
 */
export async function dragCardToColumn(
    page: Page,
    card: Locator,
    columnName: string,
    options?: { below?: Locator }
) {
    const receiving = page.getByTestId('boards-column-receiving')
    let lastError: unknown = new Error('dragCardToColumn: no attempt ran')
    for (let attempt = 0; attempt < 3; attempt++) {
        const headerBox = await stableBoxOf(columnHeader(page, columnName))
        const cardBox = await stableBoxOf(card)
        // A previous attempt's abort can still have committed the transfer once
        // its slot had actually registered. The same x-band cardsInColumn
        // buckets by: already in the target column means the move is done, and
        // re-dragging would be a same-column drag the receiving marker (foreign
        // cards only) can never confirm.
        const cardCenterX = cardBox.x + cardBox.width / 2
        if (attempt > 0 && cardCenterX > headerBox.x - 40 && cardCenterX < headerBox.x + 250) {
            return
        }
        const start = { x: cardCenterX, y: cardBox.y + cardBox.height / 2 }
        const entry = { x: headerBox.x + headerBox.width / 2, y: headerBox.y + 60 }

        // Measure the reference card at REST, before the drag: Drax's slot
        // boundaries use the pre-drag layout, and once the phantom slot shifts
        // residents down, a live re-measure would chase the shifted position
        // past the column's bottom bound — where the transfer cancels.
        const below = options?.below ? await stableBoxOf(options.below) : null

        await activateDrag(page, start)
        await travelTo(page, start, entry)
        try {
            await expect(async () => {
                await page.mouse.move(entry.x, start.y)
                await page.mouse.move(entry.x, entry.y)
                await expect(receiving).toHaveCount(1)
            }).toPass({ timeout: 4_000 })

            if (below) {
                // Settle HALF A CARD below the resting bottom edge. The margin
                // matters: the slot boundary sits at bottom + gap/2, and Drax's
                // slot math uses the hover-copy CENTER, which trails the pointer
                // by ~12px — a drop "just below" the card computes as the slot
                // above it.
                const end = { x: below.x + below.width / 2, y: below.y + below.height * 1.5 }
                await travelTo(page, entry, end)
                // Poll the marker rather than sleeping a fixed 300ms: Drax only
                // re-runs its hit-test on MOVEMENT, so the wiggle is what makes
                // the wait productive, and the assertion ends it as soon as the
                // target is registered instead of always paying the full wait.
                await expect(async () => {
                    await page.mouse.move(end.x, end.y - 4)
                    await page.mouse.move(end.x, end.y)
                    await expect(receiving).toHaveCount(1)
                }).toPass({ timeout: 4_000 })
            }
            await page.mouse.up()
            return
        } catch (error) {
            lastError = error
            await cancelDrag(page, entry, start)
        }
    }
    throw lastError
}

/**
 * Drag a card to just below another card in the SAME column. No receiving
 * marker exists for same-column drags, but the reorder PREVIEW is observable:
 * the residents between the vacated slot and the destination shift up to fill
 * it while the drag is held, so the target card leaving its resting y is the
 * signal that Drax registered the destination slot. Only then is a release
 * guaranteed to commit — Drax commits the slot its last processed drag-over
 * computed, and under load a sweep's events can all coalesce, leaving the
 * drop a silent no-op (a fixed settle used to lose that race).
 *
 * The WHOLE GESTURE retries, not just the confirmation poll. Slot origins are
 * captured at drag start and frozen for the drag's life (see stableBoxOf), so
 * a drag that started against bad geometry can never show the preview however
 * long the pointer wiggles — observed in a full-suite run as a live drag with
 * zero shift for ten straight seconds. The only recovery is what a user does
 * when a grab doesn't take: let go and try again. The abort releases at the
 * grab point, which commits nothing.
 *
 * Requires `card` to sit ABOVE `targetCard` at rest (true of every caller):
 * dragging downward past the target is what makes the target itself shift.
 */
export async function dragCardBelow(page: Page, card: Locator, targetCard: Locator) {
    const active = page.getByTestId('boards-drag-active')
    let lastError: unknown = new Error('dragCardBelow: no attempt ran')
    for (let attempt = 0; attempt < 3; attempt++) {
        const box = await stableBoxOf(targetCard)
        const cardBox = await stableBoxOf(card)
        // A previous attempt's abort can still have committed the move when its
        // preview had actually registered — if the card already sits directly
        // below the target, the reorder is done and re-dragging would wedge.
        if (cardBox.y > box.y && cardBox.y - (box.y + box.height) < 30) return
        const start = { x: cardBox.x + cardBox.width / 2, y: cardBox.y + cardBox.height / 2 }
        // Half a card past the bottom edge — see dragCardToColumn on why "just
        // below" computes as the slot above.
        const end = { x: box.x + box.width / 2, y: box.y + box.height * 1.5 }

        await activateDrag(page, start)
        await travelTo(page, start, end)
        try {
            await expect(async () => {
                // Wiggle so Drax re-runs its hit-test — it only runs on movement.
                await page.mouse.move(end.x, end.y - 4)
                await page.mouse.move(end.x, end.y)
                // A dead drag shows no shift and cannot be revived here.
                await expect(active).toHaveCount(1)
                const now = await targetCard.boundingBox()
                expect(Math.abs((now?.y ?? box.y) - box.y)).toBeGreaterThan(20)
            }).toPass({ timeout: 4_000 })
            await page.mouse.up()
            return
        } catch (error) {
            lastError = error
            await cancelDrag(page, end, start)
        }
    }
    throw lastError
}

/** Drag a column by its header to the left/right half of another column,
 *  releasing only once the insertion bar previews the drop. */
export async function dragColumn(
    page: Page,
    columnName: string,
    targetColumnName: string,
    side: 'before' | 'after'
) {
    const start = await centerOf(columnHeader(page, columnName))
    const targetHeader = columnHeader(page, targetColumnName)
    // Wait for the header before measuring it. `boundingBox()` returns null
    // for an element that exists but has not been laid out yet, and under
    // full-suite parallel load that window is wide enough to hit — which
    // surfaced as "target column header not visible" from a spec that passes
    // every time it runs alone.
    await targetHeader.waitFor({ state: 'visible' })
    const box = await targetHeader.boundingBox()
    if (!box) throw new Error('target column header not visible')
    // Header text sits near the column's left edge (COLUMN_WIDTH=284):
    // aim well inside the target half.
    const end = {
        x: side === 'before' ? box.x + 40 : box.x + 220,
        y: box.y + box.height / 2,
    }

    await activateDrag(page, start)
    await travelTo(page, start, end)

    const bar = page.getByTestId('boards-column-insertion-bar')
    await expect(async () => {
        await page.mouse.move(end.x, end.y + 30)
        await page.mouse.move(end.x, end.y)
        await expect(bar).toHaveCount(1)
    }).toPass()
    await page.mouse.up()
}

/** Board columns left-to-right, by their header text. */
export async function columnOrder(page: Page, names: string[]): Promise<string[]> {
    return page.evaluate(columnNames => {
        return Array.from(document.querySelectorAll('div'))
            .filter(el => columnNames.includes(el.textContent ?? '') && el.children.length === 0)
            .map(el => ({ name: el.textContent ?? '', x: el.getBoundingClientRect().x }))
            .filter(entry => entry.x > 0)
            .sort((a, b) => a.x - b.x)
            .map(entry => entry.name)
    }, names)
}

/** Card titles top-to-bottom within the column whose header is `name`.
 *  Columns are fixed-width; bucket cards by x-overlap with the header.
 *
 *  The card KEY is stripped before the text is read. A face renders it as its
 *  own node above the title, so a raw textContent returns "OTTER-1anchor" and
 *  every ordering assertion in these specs would have to know about keys to
 *  compare titles. */
export async function cardsInColumn(page: Page, name: string): Promise<string[]> {
    return page.evaluate(columnName => {
        const header = Array.from(document.querySelectorAll('div')).find(
            el => el.textContent === columnName && el.children.length === 0
        )
        if (!header) return []
        const headerRect = header.getBoundingClientRect()
        return Array.from(document.querySelectorAll('[data-testid^="board-card-"]'))
            .map(card => ({ card, rect: card.getBoundingClientRect() }))
            .filter(({ rect }) => {
                const center = rect.x + rect.width / 2
                return center > headerRect.x - 40 && center < headerRect.x + 250
            })
            .sort((a, b) => a.rect.y - b.rect.y)
            .map(({ card }) => {
                // The title alone: a face also carries its key, and pills
                // (due, estimate) whose text would otherwise run into the name.
                const title = card.querySelector('[data-testid="boards-card-title"]')
                if (title?.textContent) return title.textContent.trim()
                const key = card.querySelector('[data-testid="boards-card-key"]')
                const text = card.textContent ?? ''
                const keyText = key?.textContent ?? ''
                return (
                    keyText && text.startsWith(keyText) ? text.slice(keyText.length) : text
                ).trim()
            })
    }, name)
}

/**
 * Drag a backlog row onto a sprint section, releasing only after that
 * section reports receiving (`boards-section-receiving` mounts while a
 * foreign row hovers it) — dragCardToColumn turned on its side.
 *
 * The target is the lower part of the section's CONTAINER, not its title:
 * the rows sit under a header bar, and a point just below the title lands in
 * that bar rather than on the drop body. drax hit-tests the hovering row's
 * centre, which for a row grabbed at its centre is the pointer itself.
 */
export async function dragCardToSection(page: Page, row: Locator, sectionTitle: string) {
    const receiving = page.getByTestId('boards-section-receiving')
    const section = page
        .getByTestId(/^boards-section-(?!title-|receiving)/)
        .filter({
            has: page.getByTestId(/^boards-section-title-/).filter({ hasText: sectionTitle }),
        })
        .first()
    let lastError: unknown = new Error('dragCardToSection: no attempt ran')
    for (let attempt = 0; attempt < 3; attempt++) {
        const sectionBox = await stableBoxOf(section)
        const rowBox = await stableBoxOf(row)
        const start = { x: rowBox.x + rowBox.width / 2, y: rowBox.y + rowBox.height / 2 }
        const end = {
            x: sectionBox.x + sectionBox.width / 2,
            y: sectionBox.y + sectionBox.height - 16,
        }
        await activateDrag(page, start)
        await travelTo(page, start, end)
        try {
            await expect(async () => {
                await page.mouse.move(end.x, end.y - 4)
                await page.mouse.move(end.x, end.y)
                await expect(receiving).toHaveCount(1)
            }).toPass({ timeout: 4_000 })
            await page.mouse.up()
            await expect(page.getByTestId('boards-drag-active')).toHaveCount(0)
            return
        } catch (error) {
            lastError = error
            await cancelDrag(page, end, start)
        }
    }
    throw lastError
}

/**
 * Press a bulk action bar control that ACTS on one press (Archive), wherever
 * it currently lives.
 *
 * The bar is a ResponsiveToolbar: it measures itself and folds controls into a
 * More menu from the right as the row runs short of room. Which controls stay
 * on the bar is therefore a function of the VIEWPORT and of how many controls
 * the board contributes (a sprints board adds one), not something a spec can
 * assume — Desktop Chrome's 1280px is already narrow enough to fold the
 * rightmost ones, and Archive sits at that end.
 *
 * So resolve the control rather than asserting a position. Pinning a spec to
 * either state makes it fail on the other, which is how the folded Archive
 * slipped through: the bar-relative click passed locally and timed out on CI.
 *
 * `label` is the control's OVERFLOW label, which is not always its on-bar one
 * (the bar labels a button "Move", the menu row "Move to list") — the bar has
 * an icon and a word of room, the menu row a full phrase.
 */
export async function clickBulkAction(page: Page, testID: string, label: string) {
    const onBar = await fittedBulkControl(page, testID)
    if ((await onBar.count()) > 0) {
        await onBar.click()
        return
    }
    await openBulkMore(page)
    await page.getByRole('menuitem', { name: label, exact: true }).click()
}

/**
 * Open a bulk action bar PICKER (Move, Labels, Assign, …) and leave its rows on
 * screen for the caller to choose from.
 *
 * Same folding as clickBulkAction, but these controls are menus rather than
 * one-press actions, so folded they become a SUBMENU of the More menu: hover
 * the parent row to spring its rows, rather than selecting it. Either way the
 * caller ends up looking at the same rows and picks by name.
 */
export async function openBulkPicker(page: Page, testID: string, label: string) {
    const onBar = await fittedBulkControl(page, testID)
    if ((await onBar.count()) > 0) {
        await onBar.click()
        return
    }
    await openBulkMore(page)
    await page.getByRole('menuitem', { name: label, exact: true }).hover()
}

/**
 * The bulk bar's control `testID`, once the bar has fitted its items to its
 * width. Until then every item is rendered at zero opacity (which a visibility
 * check does not see), and once fitted a folded item leaves the DOM, so the
 * opacity is the signal that makes "is it on the bar" a settled question.
 */
async function fittedBulkControl(page: Page, testID: string) {
    const bar = page.getByTestId('boards-bulk-bar')
    await expect(bar.getByTestId('toolbar-row').first()).toHaveCSS('opacity', '1')
    return bar.getByTestId(testID)
}

/** The bulk bar's own overflow trigger, scoped so it never matches the header's. */
async function openBulkMore(page: Page) {
    await page.getByTestId('boards-bulk-bar').getByTestId('toolbar-more-button').click()
}

/**
 * Pick `unified` from an OPEN emoji picker, under the default skin tone.
 *
 * The skin tone is a user preference — it persists and it syncs, so the tone
 * one spec chooses is the tone every later pick by this shared account
 * renders with, on this worker or the other, in this run or the next against
 * the same database. Choosing the default first makes a pick mean the plain
 * emoji whatever ran before.
 *
 * Searches when asked: the grid is virtualized, so an emoji outside the first
 * rows is not mounted until it scrolls into view — and searching is how
 * someone actually finds a specific emoji.
 */
export async function pickEmoji(page: Page, unified: string, query?: string) {
    await page.getByTestId('emoji-tone-toggle').click()
    await page.getByTestId('emoji-tone-neutral').click()
    if (query) await page.getByTestId('emoji-search').fill(query)
    const cell = page.getByTestId(`emoji-pick-${unified}`)
    await cell.waitFor({ state: 'visible' })
    await cell.click()
}

/**
 * Open a board from the sidebar by name and wait for its header to name it.
 * For a board with no cards yet, which `openBoard` cannot gate on.
 */
export async function openBoardNamed(page: Page, name: string) {
    await page.getByTestId('package-sidebar-mounted').getByText(name, { exact: true }).click()
    await expect(page.getByTestId('boards-board-name').filter({ visible: true })).toHaveText(name)
}

/**
 * The control that reveals an opt-in section: the in-section button once the
 * section is open, else its chip. Waits for one of them first, so the choice
 * is made on a rendered card and not a half-built one.
 */
export async function sectionControl(inSection: Locator, chip: Locator): Promise<Locator> {
    await expect(inSection.or(chip).first()).toBeVisible()
    return (await inSection.count()) > 0 ? inSection : chip
}

/**
 * Open the full create form from a column's menu ("New card…"), then type the
 * title into the dialog's own title field.
 */
export async function openCreateDialog(page: Page, columnIndex: number, title: string) {
    await page
        .getByRole('button', { name: / list actions$/ })
        .nth(columnIndex)
        .click()
    await page.getByTestId('boards-column-new-card').click()
    const dialog = page.getByTestId('card-create-dialog')
    await expect(dialog).toBeVisible()
    await dialog.getByTestId('form-input-title').fill(title)
}

/**
 * Pick a card type in the open create dialog.
 *
 * The dialog shows pills for up to four types and a menu past that. Types are
 * org-wide and every spec that builds one adds to them, so which of the two
 * renders depends on what else ran first; both are waited for, then whichever
 * rendered is used.
 */
export async function pickCardType(page: Page, name: string) {
    const dialog = page.getByTestId('card-create-dialog')
    const pill = dialog.getByRole('tab', { name, exact: true })
    const menu = dialog.getByTestId('card-type-menu')
    await expect(pill.or(menu)).toBeVisible()
    // Pills and menu are exclusive, and one is rendered by now. The picker's
    // rule (pills up to four types, a menu beyond) is checked against the
    // options each one actually offers, not against the branch taken.
    if ((await menu.count()) > 0) {
        await menu.click()
        const rows = page.getByTestId(/^card-type-menu-/)
        await expect(rows.first()).toBeVisible()
        expect(await rows.count()).toBeGreaterThan(4)
        await rows.filter({ has: page.getByText(name, { exact: true }) }).click()
        await expect(menu).toContainText(name)
        return
    }
    expect(await dialog.getByRole('tab').count()).toBeLessThanOrEqual(4)
    await pill.click()
    await expect(pill).toHaveAttribute('aria-selected', 'true')
}

/**
 * A choice field's dropdown trigger, in a form cell. A select field is a
 * dropdown: the trigger is labelled "<field>: <chosen option>" and shows the
 * chosen option's label; the options are in a menu that opens from it.
 */
function choiceTrigger(scope: Page | Locator, key: string): Locator {
    return scope.getByTestId(`form-input-${key}`).locator('[aria-label*=": "]')
}

/** Choose the option labelled `label` on a choice field. */
export async function pickOption(scope: Page | Locator, key: string, label: string) {
    const trigger = choiceTrigger(scope, key)
    await trigger.click()
    // The menu is drawn in an overlay, outside the cell and the dialog.
    await trigger.page().getByRole('menuitem', { name: label, exact: true }).click()
}

/** The option a choice field has chosen; its text is the option's label. */
export function selectedOption(scope: Page | Locator, key: string): Locator {
    return choiceTrigger(scope, key)
}

/** Change the open card's type from its actions menu. */
export async function changeType(page: Page, name: string, mode: CardSurfaceMode = 'peek') {
    await cardSurface(page, mode).getByRole('button', { name: 'Card actions' }).click()
    await page.getByTestId('card-change-type').hover()
    await page
        .getByTestId(/^card-change-type-/)
        .filter({ has: page.getByText(name, { exact: true }) })
        .click()
}

export async function openShareDialog(page: Page, boardName: string) {
    await page.getByRole('button', { name: 'Share board' }).click()
    await expect(page.getByText(`Share “${boardName}”`)).toBeVisible()
}

/**
 * Mint a link at `role` and return the URL the dialog offers.
 *
 * Reads the URL from the panel rather than the clipboard: clipboard access
 * needs a permission grant that differs per browser, and the text the dialog
 * shows IS what a person would copy. Leaves the dialog open.
 */
export async function mintShareLink(page: Page, boardName: string, role: string): Promise<string> {
    await openShareDialog(page, boardName)

    await expect(page.getByText('General access')).toBeVisible()
    if (role !== 'Viewer') {
        await page.getByRole('button', { name: 'Change what the link allows' }).click()
        await page.getByRole('menuitem', { name: role }).click()
    }
    await page.getByRole('button', { name: 'Create share link' }).click()

    const url = page.getByText(/\/p\/boards\//)
    await expect(url).toBeVisible()
    const text = (await url.textContent())?.trim()
    if (!text) throw new Error('the dialog rendered no share URL')
    return text
}
