import fs from 'node:fs'
import path from 'node:path'
import { serverNotificationTypes } from '@tinycld/core/lib/packages/server-notification-types'
import { describe, expect, it } from 'vitest'
import manifest from '../manifest'

// Every notification type the server sends needs a switch in Settings →
// Notifications, or a user cannot turn it off. The switches come from the
// manifest's notificationTypes.
describe('boards notification types', () => {
    it('declares every notification type the server sends', () => {
        const serverDir = path.join(__dirname, '..', 'server')
        const { types, unresolved } = serverNotificationTypes(serverDir)
        // deliver(kind, …) in notifications.go takes the type as a parameter;
        // its callers pass the notifyType* constants, read below.
        expect([...unresolved]).toEqual(['kind'])
        const source = fs.readFileSync(path.join(serverDir, 'notifications.go'), 'utf8')
        for (const m of source.matchAll(/\bnotifyType\w+\s*=\s*"([^"]+)"/g)) types.add(m[1])

        const declared = new Set((manifest.notificationTypes ?? []).map(t => t.type))
        expect(types.size).toBeGreaterThan(5)
        expect([...types].filter(t => !declared.has(t))).toEqual([])
    })
})
