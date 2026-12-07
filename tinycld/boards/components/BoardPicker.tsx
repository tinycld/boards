import { useOrgHref } from '@tinycld/core/lib/org-routes'
import { useThemeColor } from '@tinycld/core/lib/use-app-theme'
import { useRouter } from 'expo-router'
import { Plus } from 'lucide-react-native'
import { Pressable, ScrollView, Text, View } from 'react-native'
import { boardHref, boardSegment } from '../lib/board-route'
import { useBoardsUIStore } from '../stores/boards-ui-store'
import type { BoardsProjects } from '../types'

const ROW_CLASS =
    'flex-row items-center gap-2.5 px-3 py-2.5 rounded-lg hover:bg-foreground/5 web:outline-none web:focus-visible:ring-2 web:focus-visible:ring-ring'

/**
 * What the bare `/a/boards` shows when the reader cancelled its redirect with
 * a press before it landed: the reader's boards to pick from, and a way to
 * make a new one. Without it the pane is empty, and on a phone, where the
 * sidebar is behind the drawer, there is nothing on screen to press.
 */
export function BoardPicker({ projects }: { projects: BoardsProjects[] }) {
    const router = useRouter()
    const orgHref = useOrgHref()
    const openNewBoard = useBoardsUIStore(s => s.openNewBoard)
    const mutedColor = useThemeColor('muted')
    // A replace, as the landing redirect would have done: a push would keep the
    // bare /a/boards beneath, and Back to it would start a new landing that
    // sends the reader straight back to a board.
    const rows = projects.map(project => (
        <BoardPickerRow
            key={project.id}
            project={project}
            onPress={() => router.replace(boardHref(orgHref, boardSegment(project)))}
        />
    ))

    return (
        <ScrollView
            testID="boards-board-picker"
            className="flex-1"
            contentContainerClassName="w-full max-w-[480px] self-center p-6 gap-1"
        >
            <Text className="text-[15px] font-semibold text-foreground mb-2" role="heading">
                Pick a board
            </Text>
            {rows}
            <Pressable
                accessibilityRole="button"
                accessibilityLabel="New board"
                onPress={openNewBoard}
                className="flex-row items-center gap-2 border-[1.5px] border-dashed border-foreground/15 rounded-[10px] px-4 py-2 mt-3 self-start hover:bg-foreground/5 web:outline-none web:focus-visible:ring-2 web:focus-visible:ring-ring"
            >
                <Plus size={14} color={mutedColor} strokeWidth={2.2} />
                <Text className="text-[13px] font-medium text-muted">New board</Text>
            </Pressable>
        </ScrollView>
    )
}

function BoardPickerRow({ project, onPress }: { project: BoardsProjects; onPress: () => void }) {
    return (
        <Pressable accessibilityRole="button" onPress={onPress} className={ROW_CLASS}>
            <View className="w-2.5 h-2.5 rounded-full" style={{ backgroundColor: project.color }} />
            <Text numberOfLines={1} className="flex-1 text-sm text-foreground">
                {project.name}
            </Text>
        </Pressable>
    )
}
