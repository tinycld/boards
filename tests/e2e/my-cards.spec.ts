import type { Page } from '@playwright/test'
import { expect, test } from '@playwright/test'
import { login, navigateToPackage, TEST_COLLABORATOR_EMAIL } from '@tinycld/core/e2e-helpers'
import {
    addCard,
    boardCard,
    CARD_CREATE,
    CARD_UPDATE,
    closeCardPeek,
    createBoard,
    holdRequests,
    shareBoard,
    uniqueStamp,
} from './helpers'

// The cross-board list: what is mine shows up with its board and list, the
// search box narrows it, and a row opens the card without touching the
// board selection.
//
// Drives the UI only — no raw PB writes.

const MINE = 'Prepare the demo'
const OTHER = 'Someone else will do this'

let run = 0
async function freshBoard(page: Page): Promise<string> {
    const name = `mine-${uniqueStamp()}-${run++}`
    await createBoard(page, name)
    return name
}

function peek(page: Page) {
    return page.getByTestId('boards-card-peek')
}

async function assignSelf(page: Page, title: string) {
    await boardCard(page, title).click()
    await expect(peek(page).getByText('Description', { exact: true })).toBeVisible()
    await peek(page).getByRole('button', { name: 'Assign' }).click()
    await page.getByRole('menuitemcheckbox').first().click()
    await expect(peek(page).getByRole('button', { name: 'Change assignees' })).toBeVisible()
    // The multi-select menu stays open after a pick; Escape closes it. If the
    // menu had already closed, that same Escape reaches the peek and closes
    // it instead — so the peek is closed explicitly only if it is still up.
    await page.keyboard.press('Escape')
    if ((await peek(page).count()) > 0) await closeCardPeek(page)
    await expect(peek(page)).toHaveCount(0)
}

/**
 * Assign BOTH the caller and the seeded collaborator to the same card.
 *
 * Regression for a real bug: the vendored PocketBase fork makes plain `=` on
 * a multi-relation column an ALL-match, not any-match, so a naive server-side
 * "assignees = me" filter would require the caller to be the ONLY assignee —
 * this card, with two, would silently vanish from "Assigned to me". The
 * board must be shared with the collaborator first: only a board member is an
 * assignable candidate.
 */
async function assignSelfAndCollaborator(page: Page, boardName: string, title: string) {
    await shareBoard(page, boardName, TEST_COLLABORATOR_EMAIL, 'Editor')
    await boardCard(page, title).click()
    await expect(peek(page).getByText('Description', { exact: true })).toBeVisible()
    await peek(page).getByRole('button', { name: 'Assign' }).click()
    // The picker lists display NAMES, not emails, and the roster it draws
    // from (`projectMembers` — board-project.ts) is UNSORTED: with two
    // members, `.first()` for self could just as easily resolve to the
    // collaborator, and the next click would un-toggle them instead of
    // adding a second assignee. Anchor each pick by name — the seeded
    // primary account's display name is 'Test User' (scripts/seed-db.ts's
    // TEST_DEFAULTS.userName; no exported constant for it, unlike the
    // collaborator's TEST_COLLABORATOR_NAME) and the collaborator's contains
    // "Collaborator" — same anchor card-watching.spec.ts uses.
    await page.getByRole('menuitemcheckbox', { name: /Test User/ }).click()
    await page.getByRole('menuitemcheckbox', { name: /Collaborator/ }).click()
    await expect(peek(page).getByRole('button', { name: 'Change assignees' })).toBeVisible()
    await page.keyboard.press('Escape')
    if ((await peek(page).count()) > 0) await closeCardPeek(page)
    await expect(peek(page)).toHaveCount(0)
}

async function openMyCards(page: Page) {
    await page.getByTestId('boards-sidebar-my-cards').click()
    await expect(page.getByTestId('boards-my-cards')).toBeVisible()
}

test.describe('Boards — My cards', () => {
    test.beforeEach(async ({ page }) => {
        await login(page)
        await navigateToPackage(page, 'boards')
    })

    test('lists assigned cards with their board and list, and searches', async ({ page }) => {
        const name = await freshBoard(page)
        await addCard(page, 0, MINE)
        await addCard(page, 0, OTHER)
        await assignSelf(page, MINE)

        await openMyCards(page)
        // Scoped by board name: earlier runs leave boards carrying the same
        // card title, and a row shows its board.
        const rows = page.locator('[data-testid^="boards-row-"]')
        await expect(rows.filter({ hasText: MINE }).filter({ hasText: name })).toHaveCount(1)
        await expect(rows.filter({ hasText: OTHER })).toHaveCount(0)
        const row = rows.filter({ hasText: MINE }).filter({ hasText: name })
        await expect(row).toContainText(name)
        await expect(row).toContainText('To do')

        // All cards shows the unassigned one too. Searched first: All lists
        // every card on every board in the database and the list is
        // virtualized, so an unsearched row may not be in the DOM at all.
        await page.getByTestId('boards-my-boards-mode-all').click()
        await page.getByTestId('boards-my-boards-search').fill('someone else')
        await expect(rows.filter({ hasText: OTHER }).filter({ hasText: name })).toHaveCount(1)
        await expect(rows.filter({ hasText: MINE })).toHaveCount(0)
    })

    // The dialog is mounted once by the boards layout, so it opens on every
    // boards screen, My cards included, and creating a board opens it.
    test('+ New board works from My cards', async ({ page }) => {
        await openMyCards(page)
        await createBoard(page, `mycards-new-${uniqueStamp()}`)
    })

    test('a row opens the card page', async ({ page }) => {
        const name = await freshBoard(page)
        await addCard(page, 0, MINE)
        await assignSelf(page, MINE)

        await openMyCards(page)
        await page
            .locator('[data-testid^="boards-row-"]')
            .filter({ hasText: MINE })
            .filter({ hasText: name })
            .click()
        // The full-page card: its back button reads the board's name, and the
        // body renders the description section.
        await expect(page.getByRole('button', { name: 'Back to board' })).toContainText(name)
        await expect(page.getByText('Description', { exact: true })).toBeVisible()
    })

    // A change made before the server numbered the card shows the card as that
    // change left it until the change saves: without a number, although the
    // server has assigned one. An unnumbered card has no page URL, so the row
    // opens its peek, and the URL takes the key once the number lands without
    // a new history entry.
    test('a row opens the peek of a card still unnumbered, then respells it', async ({ page }) => {
        const name = await freshBoard(page)
        const releaseCreate = await holdRequests(page, 'POST', CARD_CREATE)
        const release = await holdRequests(page, 'PATCH', CARD_UPDATE)
        await addCard(page, 0, MINE)
        await assignSelf(page, MINE)
        releaseCreate()

        await openMyCards(page)
        await page
            .locator('[data-testid^="boards-row-"]')
            .filter({ hasText: MINE })
            .filter({ hasText: name })
            .click()
        await expect(page.getByTestId('boards-card-peek')).toBeVisible()
        await expect(page).toHaveURL(/\/a\/boards\/[A-Z0-9]+\/[a-z0-9]{15}$/)

        release()
        await expect(page).toHaveURL(/\/a\/boards\/[A-Z0-9]+\/[A-Z0-9]+-1$/)

        await page.goBack()
        // One Back leaves the card: the id spelling was replaced, not left under
        // the key. The row pushed the card's board, although that board was
        // already in the stack beneath this list, so Back returns to the list.
        await expect(page).toHaveURL(/\/a\/boards\/my-cards$/)
        await expect(page.getByTestId('boards-my-cards')).toBeVisible()
        await expect(page.getByTestId('boards-card-peek')).toHaveCount(0)
    })

    test('a card with more than one assignee still lists under Assigned to me', async ({
        page,
    }) => {
        const name = await freshBoard(page)
        await addCard(page, 0, MINE)
        await assignSelfAndCollaborator(page, name, MINE)

        await openMyCards(page)
        const rows = page.locator('[data-testid^="boards-row-"]')
        await expect(rows.filter({ hasText: MINE }).filter({ hasText: name })).toHaveCount(1)
    })
})
