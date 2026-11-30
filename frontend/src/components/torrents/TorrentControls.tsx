import { ArrowDown, ArrowUp, CheckSquare, Search, SlidersHorizontal, Square } from "lucide-react";
import { useTranslation } from "react-i18next";
import DisplaySettingsButton from "@/components/DisplaySettingsButton";
import { Button } from "@/components/ui/button";
import { DropdownSelect } from "@/components/ui/DropdownSelect";
import { Input } from "@/components/ui/input";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuLabel, DropdownMenuRadioGroup,
  DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type { SortType } from "./types";

const sortOptions = [
  { value: "priority", label: "priority" },
  { value: "alphabetical", label: "name" },
  { value: "size", label: "size" },
  { value: "progress", label: "progress" },
  { value: "download_speed", label: "download" },
  { value: "upload_speed", label: "upload" },
  { value: "downloaded", label: "downloaded" },
  { value: "uploaded", label: "uploaded" },
] as const satisfies readonly { value: SortType; label: string }[];

interface TorrentControlsProps {
  searchTerm: string;
  onSearchChange: (value: string) => void;
  selectionMode: boolean;
  allSelected: boolean;
  onToggleSelectAll: () => void;
  refreshIntervalSec: number;
  isRefreshPaused: boolean;
  onRefreshIntervalChange: (value: number) => void;
  itemsPerPage: number;
  onItemsPerPageChange: (value: number) => void;
  showItemsPerPage: boolean;
  onOpenFilters: () => void;
  activeFilterCount: number;
  filteredCount: number;
  totalCount: number;
  sortType: SortType;
  sortDirection: "asc" | "desc";
  onSortChange: (type: SortType) => void;
  onSortDirectionChange: (direction: "asc" | "desc") => void;
  isLoading: boolean;
  isMobile: boolean;
}

export function TorrentControls({
  searchTerm, onSearchChange, selectionMode, allSelected, onToggleSelectAll,
  refreshIntervalSec, isRefreshPaused, onRefreshIntervalChange, itemsPerPage,
  onItemsPerPageChange, showItemsPerPage, onOpenFilters, activeFilterCount,
  filteredCount, totalCount, sortType, sortDirection, onSortChange, onSortDirectionChange,
  isLoading, isMobile,
}: TorrentControlsProps) {
  const { t } = useTranslation();
  const selectionLabel = t(!selectionMode ? "torrents.selection.enable" : allSelected
    ? "torrents.selection.disable" : "torrents.selection.selectAll");
  const SortIcon = sortDirection === "asc" ? ArrowUp : ArrowDown;
  const sortLabel = sortOptions.find(({ value }) => value === sortType)?.label ?? "priority";

  const refreshOptions = (
    <div className="flex items-center justify-between gap-2 text-xs">
      <span>{t("torrents.update")}</span>
      <DropdownSelect
        value={isRefreshPaused ? 0 : refreshIntervalSec}
        onChange={onRefreshIntervalChange}
        options={[0, 3, 5, 10, 15, 30, 60]}
        formatLabel={(value) => value === 0 ? t("torrents.refresh.paused") : `${value}s`}
        ariaLabel={t("torrents.update")}
        minWidth="5rem"
      />
    </div>
  );
  const pageOptions = showItemsPerPage && (
    <div className="flex items-center justify-between gap-2 text-xs">
      <span>{t("torrents.itemsPerPage")}</span>
      <DropdownSelect value={itemsPerPage} onChange={onItemsPerPageChange}
        options={[5, 10, 20, 50, 100]} ariaLabel={t("torrents.itemsPerPage")} minWidth="5rem" />
    </div>
  );
  const sortMenu = (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" disabled={isLoading} size="sm" className="h-11 md:h-9">
          <SortIcon />{t(`torrents.sortButtons.${sortLabel}`)}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuLabel>{t("torrents.filters.sorting")}</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={sortType} onValueChange={(value) => {
          const option = sortOptions.find((option) => option.value === value);
          if (option) onSortChange(option.value);
        }}>
          {sortOptions.map(({ value, label }) => (
            <DropdownMenuRadioItem key={value} value={value} className="max-md:min-h-11">
              {t(`torrents.sortButtons.${label}`)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuRadioGroup value={sortDirection} onValueChange={(value) => {
          if (value === "asc" || value === "desc") onSortDirectionChange(value);
        }}>
          <DropdownMenuRadioItem value="asc" className="max-md:min-h-11">{t("torrents.ascending")}</DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="desc" className="max-md:min-h-11">{t("torrents.descending")}</DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );

  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="relative basis-full md:min-w-40 md:flex-1">
        <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input data-torrent-search type="search" placeholder={t("torrents.search")} aria-label={t("torrents.search")}
          className="h-11 pl-9 md:h-9" value={searchTerm}
          onChange={(event) => { onSearchChange(event.target.value); }} disabled={isLoading} />
      </div>
      <Button variant={selectionMode ? "secondary" : "outline"} size="sm" className="h-11 md:h-9"
        onClick={onToggleSelectAll} disabled={isLoading} aria-label={selectionLabel} title={selectionLabel}>
        {allSelected ? <CheckSquare /> : <Square />}
        <span className="md:sr-only">{selectionMode ? selectionLabel : t("torrents.select")}</span>
      </Button>
      <Button variant={activeFilterCount ? "secondary" : "outline"} size="sm" className="h-11 md:h-9"
        onClick={onOpenFilters} disabled={isLoading}>
        <SlidersHorizontal />{t("torrents.filters.title")}
        {activeFilterCount > 0 && <span className="rounded-sm bg-background px-1.5 tabular-nums">{activeFilterCount}</span>}
      </Button>
      {!isMobile && sortMenu}
      <DisplaySettingsButton disabled={isLoading}>
        {isMobile && <div className="flex justify-between items-center gap-2 text-xs">
          <span>{t("torrents.filters.sorting")}</span>{sortMenu}
        </div>}
        {refreshOptions}
        {pageOptions}
      </DisplaySettingsButton>
      {!isLoading && (
        <span className="ml-auto text-xs text-muted-foreground tabular-nums">
          {filteredCount === totalCount ? totalCount : `${filteredCount} ${t("torrents.of")} ${totalCount}`} {t("torrents.torrents")}
        </span>
      )}
    </div>
  );
}
