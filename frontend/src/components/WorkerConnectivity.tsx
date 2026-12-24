import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle, Loader2, RefreshCw } from "lucide-react";
import { toast } from "sonner";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { workerService } from "@/services/workers";
import type { GluetunConfig, GluetunConfigInput, WorkerConnectivity as Connectivity } from "@/types/worker";

type AuthMode = "none" | "apiKey" | "basic";

const authModeOf = (config: GluetunConfig): AuthMode => {
  if (config.has_api_key) {
    return "apiKey";
  }
  if (config.username || config.has_password) {
    return "basic";
  }
  return "none";
};

function Field({ label, value }: Readonly<{ label: string; value: string }>) {
  return (
    <div className="space-y-1">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="font-mono text-sm">{value}</p>
    </div>
  );
}

function GluetunSettings({ workerId, onChanged }: Readonly<{ workerId: string; onChanged: () => void }>) {
  const { t } = useTranslation();
  const [config, setConfig] = useState<GluetunConfig | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [url, setUrl] = useState("");
  const [authMode, setAuthMode] = useState<AuthMode>("none");
  const [apiKey, setApiKey] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [saving, setSaving] = useState(false);
  const [removing, setRemoving] = useState(false);

  const apply = useCallback((next: GluetunConfig) => {
    setConfig(next);
    setEnabled(next.enabled);
    setUrl(next.url);
    setAuthMode(authModeOf(next));
    setUsername(next.username);
    setApiKey("");
    setPassword("");
  }, []);

  useEffect(() => {
    void (async () => {
      const response = await workerService.getGluetunConfig(workerId);
      if (response.error) {
        toast.error(response.error);
      } else if (response.data) {
        apply(response.data);
      }
    })();
  }, [workerId, apply]);

  const save = async () => {
    if (url.trim() === "") {
      toast.error(t("workers.connectivity.gluetun.urlRequired", "Enter the control server URL"));
      return;
    }
    // A credential left blank is not sent, so the stored one is kept; the
    // credentials of the mode that was not picked are cleared.
    const input: GluetunConfigInput = { enabled, url: url.trim() };
    input.api_key = authMode === "apiKey" ? apiKey || undefined : "";
    input.username = authMode === "basic" ? username : "";
    input.password = authMode === "basic" ? password || undefined : "";
    setSaving(true);
    const response = await workerService.saveGluetunConfig(workerId, input);
    setSaving(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    if (response.data) {
      apply(response.data);
    }
    toast.success(t("workers.connectivity.gluetun.saved", "Gluetun settings saved"));
    onChanged();
  };

  const remove = async () => {
    setRemoving(true);
    const response = await workerService.deleteGluetunConfig(workerId);
    setRemoving(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    apply({ configured: false, enabled: false, url: "", username: "", has_api_key: false, has_password: false, last_checked_at: null, last_synced_at: null, last_port: null, last_error: "" });
    toast.success(t("workers.connectivity.gluetun.removed", "Gluetun settings removed"));
    onChanged();
  };

  const unchanged = t("workers.connectivity.gluetun.unchanged", "Unchanged, type to replace");
  const modes: { mode: AuthMode; label: string }[] = [
    { mode: "none", label: t("workers.connectivity.gluetun.authNone", "None") },
    { mode: "apiKey", label: t("workers.connectivity.gluetun.authApiKey", "API key") },
    { mode: "basic", label: t("workers.connectivity.gluetun.authBasic", "Username and password") },
  ];

  return (
    <section className="space-y-4 rounded-lg border p-4">
      <div className="space-y-1">
        <h3 className="font-medium">{t("workers.connectivity.gluetun.title", "Gluetun port forwarding")}</h3>
        <p className="text-sm text-muted-foreground">
          {t("workers.connectivity.gluetun.description", "Follow the port forwarded by the Gluetun VPN this worker runs behind.")}
        </p>
      </div>
      <div className="flex items-center gap-3">
        <Switch id="gluetun-enabled" checked={enabled} onCheckedChange={setEnabled} />
        <Label htmlFor="gluetun-enabled">{t("workers.connectivity.gluetun.enabled", "Sync the port automatically")}</Label>
      </div>
      <div className="space-y-2">
        <Label htmlFor="gluetun-url">{t("workers.connectivity.gluetun.url", "Control server URL")}</Label>
        <Input
          id="gluetun-url"
          value={url}
          placeholder="http://gluetun:8000"
          onChange={(event) => { setUrl(event.target.value); }}
        />
        <p className="text-xs text-muted-foreground">{t("workers.connectivity.gluetun.urlHint", "For example http://gluetun:8000")}</p>
      </div>
      <div className="space-y-2">
        <Label>{t("workers.connectivity.gluetun.auth", "Authentication")}</Label>
        <div className="flex flex-wrap gap-2">
          {modes.map(({ mode, label }) => (
            <Button
              key={mode}
              type="button"
              size="sm"
              variant={authMode === mode ? "default" : "outline"}
              aria-pressed={authMode === mode}
              onClick={() => { setAuthMode(mode); }}
            >
              {label}
            </Button>
          ))}
        </div>
      </div>
      {authMode === "apiKey" && (
        <div className="space-y-2">
          <Label htmlFor="gluetun-api-key">{t("workers.connectivity.gluetun.apiKey", "API key")}</Label>
          <Input
            id="gluetun-api-key"
            type="password"
            autoComplete="off"
            value={apiKey}
            placeholder={config?.has_api_key ? unchanged : ""}
            onChange={(event) => { setApiKey(event.target.value); }}
          />
        </div>
      )}
      {authMode === "basic" && (
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-2">
            <Label htmlFor="gluetun-username">{t("workers.connectivity.gluetun.username", "Username")}</Label>
            <Input
              id="gluetun-username"
              autoComplete="off"
              value={username}
              onChange={(event) => { setUsername(event.target.value); }}
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="gluetun-password">{t("workers.connectivity.gluetun.password", "Password")}</Label>
            <Input
              id="gluetun-password"
              type="password"
              autoComplete="off"
              value={password}
              placeholder={config?.has_password ? unchanged : ""}
              onChange={(event) => { setPassword(event.target.value); }}
            />
          </div>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="button" disabled={saving || removing} onClick={() => { void save(); }}>
          {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          {saving ? t("workers.connectivity.gluetun.saving", "Saving...") : t("workers.connectivity.gluetun.save", "Save")}
        </Button>
        {config?.configured && (
          <Button type="button" variant="outline" disabled={saving || removing} onClick={() => { void remove(); }}>
            {t("workers.connectivity.gluetun.remove", "Remove")}
          </Button>
        )}
      </div>
    </section>
  );
}

export function WorkerConnectivity({ workerId, isAdmin }: Readonly<{ workerId: string; isAdmin: boolean }>) {
  const { t, i18n } = useTranslation();
  const [status, setStatus] = useState<Connectivity | null>(null);
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    const response = await workerService.getConnectivity(workerId);
    if (response.error) {
      toast.error(response.error);
    } else {
      setStatus(response.data ?? null);
    }
    setLoading(false);
  }, [workerId]);

  useEffect(() => {
    void load();
  }, [load]);

  const syncNow = async () => {
    setSyncing(true);
    const response = await workerService.syncGluetunPort(workerId);
    setSyncing(false);
    if (response.error || !response.data) {
      toast.error(response.error ?? t("workers.connectivity.syncFailed", "Could not sync the port"));
    } else if (response.data.changed) {
      toast.success(t("workers.connectivity.syncedChanged", "Listen port changed to {{port}}", { port: response.data.forwarded_port }));
    } else {
      toast.success(t("workers.connectivity.syncedUnchanged", "Listen port already {{port}}", { port: response.data.forwarded_port }));
    }
    await load();
  };

  const notAvailable = t("workers.connectivity.notAvailable", "Not available");
  const never = t("workers.connectivity.never", "Never");
  const formatTime = (value: string | null) => (value ? new Date(value).toLocaleString(i18n.language) : never);
  const port = (value: number | null) => (value === null ? notAvailable : String(value));
  const connectionLabel = (value: string) => {
    switch (value) {
      case "connected":
        return t("workers.connectivity.connected", "Connected");
      case "firewalled":
        return t("workers.connectivity.firewalled", "Firewalled");
      case "disconnected":
        return t("workers.connectivity.disconnected", "Disconnected");
      default:
        return t("workers.connectivity.unknown", "Unknown");
    }
  };

  if (loading && !status) {
    return (
      <div className="flex items-center justify-center gap-2 py-12 text-muted-foreground">
        <Loader2 className="h-5 w-5 animate-spin" />
        {t("workers.connectivity.loading", "Loading connectivity...")}
      </div>
    );
  }

  return (
    <div className="space-y-4">
      {status && (
        <section className="space-y-4 rounded-lg border p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="font-medium">{t("workers.connectivity.status", "Status")}</h3>
              <Badge variant={status.connection_status === "connected" ? "default" : "secondary"}>
                {connectionLabel(status.connection_status)}
              </Badge>
              {status.in_sync !== null && (
                <Badge variant={status.in_sync ? "outline" : "destructive"}>
                  {status.in_sync ? t("workers.connectivity.inSync", "Ports match") : t("workers.connectivity.outOfSync", "Ports differ")}
                </Badge>
              )}
            </div>
            <div className="flex gap-2">
              <Button type="button" size="sm" variant="outline" disabled={loading || syncing} onClick={() => { void load(); }}>
                <RefreshCw className={`mr-2 h-4 w-4 ${loading ? "animate-spin" : ""}`} />
                {t("workers.connectivity.refresh", "Refresh")}
              </Button>
              {isAdmin && status.gluetun_configured && (
                <Button type="button" size="sm" disabled={syncing} onClick={() => { void syncNow(); }}>
                  {syncing && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                  {syncing ? t("workers.connectivity.syncing", "Syncing...") : t("workers.connectivity.syncNow", "Sync port now")}
                </Button>
              )}
            </div>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            {status.gluetun_configured && (
              <>
                <Field label={t("workers.connectivity.vpnIp", "VPN public IP")} value={status.vpn_public_ip ?? notAvailable} />
                <Field label={t("workers.connectivity.forwardedPort", "Forwarded port (Gluetun)")} value={port(status.forwarded_port)} />
              </>
            )}
            <Field label={t("workers.connectivity.qbittorrentPort", "qBittorrent listen port")} value={port(status.qbittorrent_port)} />
            {status.gluetun_configured && (
              <>
                <Field label={t("workers.connectivity.lastSynced", "Last port change")} value={formatTime(status.last_synced_at)} />
                <Field label={t("workers.connectivity.lastChecked", "Last check")} value={formatTime(status.last_checked_at)} />
              </>
            )}
          </div>
          {status.gluetun_error && (
            <Alert variant="destructive">
              <AlertTriangle className="h-4 w-4" />
              <AlertDescription>{t("workers.connectivity.gluetunError", "Could not read Gluetun: {{error}}", { error: status.gluetun_error })}</AlertDescription>
            </Alert>
          )}
          {status.qbittorrent_error && (
            <Alert variant="destructive">
              <AlertTriangle className="h-4 w-4" />
              <AlertDescription>{t("workers.connectivity.qbittorrentError", "Could not read qBittorrent: {{error}}", { error: status.qbittorrent_error })}</AlertDescription>
            </Alert>
          )}
          {status.last_error && (
            <Alert variant="destructive">
              <AlertTriangle className="h-4 w-4" />
              <AlertDescription>{t("workers.connectivity.lastError", "The last sync failed and left the port unchanged: {{error}}", { error: status.last_error })}</AlertDescription>
            </Alert>
          )}
        </section>
      )}
      {isAdmin && (
        <GluetunSettings
          workerId={workerId}
          onChanged={() => { void load(); }}
        />
      )}
    </div>
  );
}
