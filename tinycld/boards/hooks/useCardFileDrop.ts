import { uploadFileToPickedFile } from '@tinycld/core/file-viewer/picked-file'
import { useAuth } from '@tinycld/core/lib/auth'
import { useFileDrop } from '@tinycld/core/lib/file-drop/use-file-drop'
import { notify } from '@tinycld/core/lib/notify'
import { uploadCardFiles } from './useAttachmentMutations'

/**
 * Makes a board card face an OS file drop target (web only): dropping files
 * attaches them to that card without opening it.
 *
 * Errors surface as a toast rather than only the upload store's error row —
 * that row renders in DetailAttachments, which is not mounted while the card
 * is closed, so without the toast a failed drop would vanish silently.
 *
 * `acceptsFiles` is the board's gate (useFaceAttachmentsGate): a card whose
 * type hides Attachments takes no drop, and a toast says why, so the files
 * are not ignored without a word.
 */
export function useCardFileDrop(
    cardId: string,
    projectId: string,
    canEdit: boolean,
    acceptsFiles: (cardId: string) => boolean
) {
    const { user } = useAuth({ throwIfAnon: false })
    const userId = user?.id ?? ''
    const { isDragging, dropRef } = useFileDrop({
        isEnabled: canEdit && userId !== '',
        onFiles: files => {
            if (acceptsFiles(cardId)) void attachDroppedFiles(cardId, projectId, userId, files)
            else refuseDroppedFiles(cardId, files)
        },
    })
    return { isDropTarget: isDragging, dropRef }
}

/**
 * Tells the user that files dropped on a card whose type hides Attachments
 * were not attached. Shared by the card face and the open card.
 */
export function refuseDroppedFiles(cardId: string, files: File[]) {
    for (const file of files) {
        notify.emit({
            event: 'boards.attachment_refused',
            title: 'File not attached',
            body: `This card's type has no attachments, so ${file.name} was not attached`,
            durationMs: 6000,
            data: { card: cardId, name: file.name },
        })
    }
}

async function attachDroppedFiles(
    cardId: string,
    projectId: string,
    userId: string,
    files: File[]
) {
    const results = await uploadCardFiles({
        cardId,
        projectId,
        userId,
        files: files.map(uploadFileToPickedFile),
    })
    for (const failed of results.filter(r => r.storedFile === null)) {
        notify.emit({
            event: 'boards.attachment_failed',
            title: 'Attachment failed',
            body: `Couldn't attach ${failed.name}`,
            durationMs: 6000,
            data: { card: cardId, name: failed.name },
        })
    }
}
