import { useEffect, useState, useCallback, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Switch } from "@/components/ui/switch";
import { LayoutGrid, LayoutList, Table2, Rows3, Minimize2, Droplets } from "lucide-react";
import { api } from "@/lib/api";
import { preferencesService, type UserPreferences } from "@/services/preferences";
import { toast } from "sonner";

const DISPLAY_MODES = [
  { value: "table", label: "profile.display.modes.table", icon: Table2 },
  { value: "card", label: "profile.display.modes.card", icon: LayoutGrid },
  { value: "card_b", label: "profile.display.modes.cardCompact", icon: Rows3 },
  { value: "list", label: "profile.display.modes.list", icon: LayoutList },
] as const;

export default function DisplaySettingsButton({ children, disabled }: { children?: ReactNode; disabled?: boolean }) {
  const { t } = useTranslation();
  const [displayMode, setDisplayMode] = useState<UserPreferences["torrent_display_mode"]>(preferencesService.getDefaults().torrent_display_mode);
  const [compact, setCompact] = useState(false);
  const [blurIntensity, setBlurIntensity] = useState(50);
  const [isLoading, setIsLoading] = useState(false);

  useEffect(() => {
    const cached = preferencesService.load();
    if (cached) {
      setDisplayMode(cached.torrent_display_mode);
      setCompact(cached.compact);
      setBlurIntensity(cached.background_image_blur_intensity);
    }

    const handlePreferencesUpdated = () => {
      const prefs = preferencesService.load();
      if (prefs) {
        setDisplayMode(prefs.torrent_display_mode);
        setCompact(prefs.compact);
        setBlurIntensity(prefs.background_image_blur_intensity);
      }
    };

    window.addEventListener("storage", handlePreferencesUpdated);
    window.addEventListener("preferencesUpdated", handlePreferencesUpdated);
    return () => {
      window.removeEventListener("storage", handlePreferencesUpdated);
      window.removeEventListener("preferencesUpdated", handlePreferencesUpdated);
    };
  }, []);

  const updatePreference = useCallback(async (key: string, value: unknown) => {
    setIsLoading(true);
    try {
      const response = await api.put<UserPreferences>("/profile/preferences", { [key]: value });
      if (response.data) {
        setDisplayMode(response.data.torrent_display_mode);
        setCompact(response.data.compact);
        setBlurIntensity(response.data.background_image_blur_intensity);
        preferencesService.save(response.data);
        window.dispatchEvent(new Event("preferencesUpdated"));
      }
    } catch (error) {
      console.error(`Failed to update ${key}:`, error);
      toast.error(t("profile.display.preferencesError"));
    } finally {
      setIsLoading(false);
    }
  }, [t]);

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant={children ? "outline" : "ghost"} size="icon"
          aria-label={t("profile.display.title")} title={t("profile.display.title")}
          disabled={disabled} className="size-11 md:size-9">
          <LayoutGrid />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72 max-w-[calc(100vw-1rem)] space-y-3">
        <div className="space-y-2">
          <p className="text-xs font-medium">{t("profile.display.torrentDisplayMode")}</p>
          <div className="grid grid-cols-2 gap-1.5">
            {DISPLAY_MODES.map(({ value, label, icon: Icon }) => (
              <Button key={value} type="button" variant={displayMode === value ? "secondary" : "outline"}
                size="sm" className="h-auto min-h-10 justify-start whitespace-normal py-1 text-left text-xs"
                aria-pressed={displayMode === value} disabled={isLoading}
                onClick={() => { void updatePreference("torrent_display_mode", value); }}>
                <Icon />{t(label)}
              </Button>
            ))}
          </div>
        </div>
        <Separator />
        <label className="flex items-center justify-between gap-2 text-xs">
          <span className="inline-flex items-center gap-2"><Minimize2 className="size-4 text-muted-foreground" />{t("profile.display.compactMode")}</span>
          <Switch checked={compact} disabled={isLoading} onCheckedChange={(value) => { void updatePreference("compact", value); }} />
        </label>
        <label className="block space-y-2 text-xs">
          <span className="flex items-center gap-2"><Droplets className="size-4 text-muted-foreground" />{t("profile.display.blurIntensity")}</span>
          <span className="flex items-center gap-2">
            <input type="range" min="0" max="100" value={blurIntensity} disabled={isLoading}
              onChange={(event) => { setBlurIntensity(event.currentTarget.valueAsNumber); }}
              onPointerUp={(event) => { void updatePreference("background_image_blur_intensity", event.currentTarget.valueAsNumber); }}
              onKeyUp={(event) => {
                if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End", "PageUp", "PageDown"].includes(event.key)) {
                  void updatePreference("background_image_blur_intensity", event.currentTarget.valueAsNumber);
                }
              }}
              className="min-w-0 flex-1 accent-primary" />
            <span className="w-7 text-right text-muted-foreground tabular-nums">{blurIntensity}</span>
          </span>
        </label>
        {children && <><Separator />{children}</>}
      </PopoverContent>
    </Popover>
  );
}
