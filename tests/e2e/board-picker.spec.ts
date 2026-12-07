import type { Page } from '@playwright/test'
import { expect, test } from '@playwright/test'
import { login } from '@tinycld/core/e2e-helpers'
import { holdRequests } from './helpers'

// The bare /a/boards sends the reader on to a board. A press made before that
// redirect lands cancels it (the reader always wins), and the route then shows
// a board picker rather than an empty pane.
//
// The redirect waits for the board list, so the spec holds the list's request,
// presses a key while it is held, then lets it through: the press is then
// certain to come before the redirect, which a race against it would not be.
// The hold only delays a read; nothing is written outside the UI.

const SEEDED_BOARD = 'Product launch'
const PHONE = { width: 390, height: 844 }

const BOARD_LIST = /\/api\/collections\/boards_projects\/records/

async function landWithRedirectCancelled(page: Page) {
    // Hold before sign-in and start at the bare /a/boards: the post-login
    // landing goes to the user's last place, often a board other specs opened,
    // and would pass /a/boards before a hold set after login.
    const release = await holdRequests(page, 'GET', BOARD_LIST)
    await login(page, { startAt: '/a/boards' })
    // The landing starts when the index screen renders, which can be after the
    // package is marked active (its chunk may still be loading). A press before
    // that is not a cancel, so wait for the screen first.
    await expect(page.getByTestId('boards-index')).toBeAttached()
    // A press that does not navigate: it still cancels the landing.
    await page.keyboard.press('Shift')
    release()
}

/**
 * Back from the picked board goes to the screen before Boards. A push would
 * keep the bare /a/boards beneath, and Back to it would start a new landing
 * that sends the reader straight back to a board.
 */
async function expectBackLeavesBoards(page: Page) {
    await page.goBack()
    await expect(page).not.toHaveURL(/\/a\/boards/)
    await expect(page.getByTestId('pkg-active-boards')).toHaveCount(0)
}

function picker(page: Page) {
    return page.getByTestId('boards-board-picker')
}

for (const [size, viewport] of [
    ['desktop', null],
    ['phone', PHONE],
] as const) {
    test(`a cancelled landing shows a board picker (${size})`, async ({ page }) => {
        await landWithRedirectCancelled(page)
        if (viewport) await page.setViewportSize(viewport)

        await expect(picker(page)).toBeVisible()
        await expect(page).toHaveURL(/\/a\/boards$/)
        await expect(
            picker(page).getByRole('button', { name: 'New board', exact: true })
        ).toBeVisible()

        await picker(page).getByText(SEEDED_BOARD, { exact: true }).click()
        await expect(page.getByTestId('boards-board-name').filter({ visible: true })).toHaveText(
            SEEDED_BOARD
        )
        await expect(picker(page)).toHaveCount(0)

        await expectBackLeavesBoards(page)
    })
}

test('a board picked in the sidebar from a cancelled landing replaces the landing', async ({
    page,
}) => {
    await landWithRedirectCancelled(page)
    await expect(picker(page)).toBeVisible()
    await page.getByTestId('boards-sidebar').getByText(SEEDED_BOARD, { exact: true }).click()
    await expect(page.getByTestId('boards-board-name').filter({ visible: true })).toHaveText(
        SEEDED_BOARD
    )
    await expectBackLeavesBoards(page)
})

test('the picker opens the New board dialog', async ({ page }) => {
    await landWithRedirectCancelled(page)
    await picker(page).getByRole('button', { name: 'New board', exact: true }).click()
    await expect(page.getByPlaceholder('Product launch')).toBeVisible()
})
