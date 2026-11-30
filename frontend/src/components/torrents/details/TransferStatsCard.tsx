import type { LucideIcon } from "lucide-react";
import { ArrowDownUp, Download, Upload, Users, UserPlus } from "lucide-react";
import { useTranslation } from "react-i18next";
import { DetailCard } from "./DetailCard";
import { formatBytes, formatBytesPerSecond } from "@/utils/bytes";
import type { Task } from "@/types/torrent";

interface TransferStatsCardProps {
  torrent: Task;
}

interface StatTileProps {
  icon: LucideIcon;
  label: string;
  value: string;
  /** Secondary muted value (e.g. speed, connected count) */
  sub?: string;
  colorClass: string;
}

function StatTile({ icon: Icon, label, value, sub, colorClass }: Readonly<StatTileProps>) {
  return (
    <div className="flex h-full min-w-0 flex-col gap-1 rounded-md bg-muted/40 px-2 py-1.5">
      <div className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
        <Icon className={`size-3.5 shrink-0 ${colorClass}`} />
        <span>{label}</span>
      </div>
      <div className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 font-mono tabular-nums">
        <span className="text-xs font-semibold">{value}</span>
        {sub && <span className="text-[10px] text-muted-foreground">{sub}</span>}
      </div>
    </div>
  );
}

export function TransferStatsCard({ torrent }: TransferStatsCardProps) {
  const { t } = useTranslation();

  const downAmount = torrent.network?.download?.amount || 0;
  const upAmount = torrent.network?.upload?.amount || 0;

  const seeders = torrent.pairs?.swarm_seeders ?? 0;
  const leechers = torrent.pairs?.swarm_leechers ?? 0;

  const connSeeders = torrent.pairs?.seeders ?? 0;
  const connLeechers = torrent.pairs?.leechers ?? 0;

  return (
    <DetailCard icon={ArrowDownUp} title={t("torrentDetails.network.title", { defaultValue: "Rede e Pares" })}>
      <div className="grid h-full grid-cols-2 auto-rows-fr gap-1.5">
        <StatTile
          icon={Download}
          label={t("torrentDetails.download.title", { defaultValue: "Download" })}
          value={formatBytes(downAmount)}
          sub={torrent.network?.download?.speed ? formatBytesPerSecond(torrent.network.download.speed) : undefined}
          colorClass="text-blue-500"
        />
        <StatTile
          icon={Upload}
          label={t("torrentDetails.upload.title", { defaultValue: "Upload" })}
          value={formatBytes(upAmount)}
          sub={torrent.network?.upload?.speed ? formatBytesPerSecond(torrent.network.upload.speed) : undefined}
          colorClass="text-green-500"
        />
        <StatTile
          icon={Users}
          label={t("torrentDetails.swarm.seeders", { defaultValue: "Seeders" }).replace(":", "")}
          value={String(seeders)}
          sub={connSeeders ? `(${connSeeders})` : undefined}
          colorClass="text-emerald-500"
        />
        <StatTile
          icon={UserPlus}
          label={t("torrentDetails.swarm.leechers", { defaultValue: "Leechers" }).replace(":", "")}
          value={String(leechers)}
          sub={connLeechers ? `(${connLeechers})` : undefined}
          colorClass="text-amber-500"
        />
      </div>
    </DetailCard>
  );
}
