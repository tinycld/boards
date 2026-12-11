import { expect, type Page, test } from '@playwright/test'
import { login, navigateToPackage } from '@tinycld/core/e2e-helpers'
import { createBoard, uniqueStamp } from './helpers'

// On a phone the board list is in the slide-in drawer, not a docked sidebar.
// The board header's menu button is the visible way to open that drawer, and
// so the only visible way to switch boards (tinycld/tinycld#571).

const SEEDED_BOARD = 'Product launch'
const PHONE = { width: 390, height: 844 }

function boardName(page: Page) {
    return page.getByTestId('boards-board-name').filter({ visible: true })
}

test('switches boards from the drawer on a phone', async ({ page }) => {
    const name = `switch-${uniqueStamp()}`
    await login(page)
    // navigateToPackage clicks the desktop rail, which a phone does not show.
    await navigateToPackage(page, 'boards')
    await createBoard(page, name)
    await page.setViewportSize(PHONE)

    const sidebar = page.getByTestId('boards-sidebar').filter({ visible: true })
    await expect(boardName(page)).toHaveText(name)

    await page.getByTestId('boards-drawer-toggle').filter({ visible: true }).click()
    await sidebar.getByText(SEEDED_BOARD, { exact: true }).click()
    await expect(boardName(page)).toHaveText(SEEDED_BOARD)
    // Picking a board closes the drawer, so the board is usable at once.
    await expect(sidebar).not.toBeInViewport()

    await page.getByTestId('boards-drawer-toggle').filter({ visible: true }).click()
    await sidebar.getByText(name, { exact: true }).click()
    await expect(boardName(page)).toHaveText(name)
})
