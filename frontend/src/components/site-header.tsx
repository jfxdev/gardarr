import { Moon, Sun } from "lucide-react"
import { useTranslation } from "react-i18next"

import DisplaySettingsButton from "@/components/DisplaySettingsButton"
import VariantColorSelectButton from "@/components/VariantColorSelectButton"
import { Button } from "@/components/ui/button"
import { AddTorrentButton } from "@/components/AddTorrentButton"
import { SidebarTrigger } from "@/components/ui/sidebar"

export function SiteHeader({
  title,
  isDark,
  onToggleTheme,
  onAddTorrent,
  showDisplaySettings,
}: {
  title: string
  isDark: boolean
  onToggleTheme: () => void
  onAddTorrent: () => void
  showDisplaySettings: boolean
}) {
  const { t } = useTranslation()

  return (
    <header className="flex h-[calc(var(--header-height)+env(safe-area-inset-top))] shrink-0 items-center border-b bg-background pt-[env(safe-area-inset-top)]">
      <div className="flex w-full min-w-0 items-center gap-1 px-2 md:gap-3 md:px-5">
        <SidebarTrigger
          aria-label={t("navigation.toggleSidebar")}
          className="size-11 md:size-8"
        />
        <h1 className="min-w-0 truncate text-sm font-semibold tracking-tight md:text-base">{title}</h1>
        <div className="ml-auto flex shrink-0 items-center gap-1 md:gap-2">
          <Button
            variant="ghost"
            size="icon"
            aria-label={t("theme.toggle")}
            onClick={onToggleTheme}
            className="size-11 md:size-8"
          >
            {isDark ? <Sun className="size-4" /> : <Moon className="size-4" />}
          </Button>
          <VariantColorSelectButton />
          {showDisplaySettings && <DisplaySettingsButton />}
          <AddTorrentButton size="sm" className="size-11 md:h-9 md:w-auto"
            onClick={onAddTorrent} aria-label={t("torrents.addTorrent")} title={t("torrents.addTorrent")}>
            <span className="hidden md:inline">{t("torrents.addTorrent")}</span>
          </AddTorrentButton>
        </div>
      </div>
    </header>
  )
}
