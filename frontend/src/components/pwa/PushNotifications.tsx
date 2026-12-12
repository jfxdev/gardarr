import { useEffect, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Bell, BellOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { applicationServerKey, pushCapability, pushEvents, pushService, unsubscribeCurrentPush, type PushDevice } from "@/services/push";

const pendingRegistrationKey = "gardarr.push.registrationPending";

type Config = NonNullable<Awaited<ReturnType<typeof pushService.config>>["data"]>;

export function PushNotifications() {
  const { t, i18n } = useTranslation();
  const [capability, setCapability] = useState(pushCapability);
  const [config, setConfig] = useState<Config | null>(null);
  const [registration, setRegistration] = useState<ServiceWorkerRegistration>();
  const [localSubscription, setLocalSubscription] = useState<PushSubscription | null>();
  const [registrationPending, setRegistrationPending] = useState(
    () => sessionStorage.getItem(pendingRegistrationKey) === "1",
  );
  const [loading, setLoading] = useState(true);
  const [revision, setRevision] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const current = config?.devices.find((device) => device.current);

  useEffect(() => {
    const refreshCapability = () => { setCapability(pushCapability()); };
    const serviceWorker = "serviceWorker" in navigator ? navigator.serviceWorker : undefined;
    window.addEventListener("focus", refreshCapability);
    serviceWorker?.addEventListener("controllerchange", refreshCapability);
    return () => {
      window.removeEventListener("focus", refreshCapability);
      serviceWorker?.removeEventListener("controllerchange", refreshCapability);
    };
  }, []);

  useEffect(() => {
    // An older controller doesn't recognize the network-only push endpoints.
    if (capability === "pending") return;

    const abort = new AbortController();
    const isCancelled = () => abort.signal.aborted;
    const load = async () => {
      setLoading(true);
      setError(false);
      try {
        const result = await pushService.config(abort.signal);
        if (isCancelled()) return;
        if (!result.data) {
          setError(true);
          return;
        }
        setConfig(result.data);
        if (capability === "ready") {
          const worker = await navigator.serviceWorker.getRegistration();
          if (isCancelled()) return;
          setRegistration(worker);
          // An unreachable push provider may delay this probe. The server
          // device list and the activation button can still be shown.
          void worker?.pushManager.getSubscription().then((subscription) => {
            if (!isCancelled()) setLocalSubscription(subscription);
          }).catch(() => {});
        }
      } catch {
        if (!isCancelled()) setError(true);
      } finally {
        if (!isCancelled()) setLoading(false);
      }
    };
    void load();
    return () => { abort.abort(); };
  }, [capability, revision]);

  const activate = async () => {
    if (!config || !registration) return;

    setBusy(true);
    setError(false);
    let timeout: ReturnType<typeof setTimeout> | undefined;
    try {
      let subscription = registrationPending ? localSubscription : null;
      if (!registrationPending && localSubscription && !current) {
        await localSubscription.unsubscribe();
      }

      // subscribe() can prompt for permission during this button's click.
      subscription ??= await Promise.race([
        registration.pushManager.subscribe({
          userVisibleOnly: true,
          applicationServerKey: applicationServerKey(config.public_key),
        }),
        new Promise<never>((_, reject) => {
          timeout = setTimeout(() => { reject(new Error("Push subscription timed out")); }, 15_000);
        }),
      ]);
      // Keep reconnect available until the server acknowledges this subscription.
      sessionStorage.setItem(pendingRegistrationKey, "1");
      setRegistrationPending(true);
      setLocalSubscription(subscription);
      const result = await pushService.register(subscription, i18n.language, t("profile.push.defaultLabel"));
      if (result.error) {
        setError(true);
        return;
      }
      sessionStorage.removeItem(pendingRegistrationKey);
      setRegistrationPending(false);
      setRevision((value) => value + 1);
    } catch {
      if (Notification.permission !== "denied") setError(true);
    } finally {
      clearTimeout(timeout);
      setCapability(pushCapability());
      setBusy(false);
    }
  };

  const updateDevice = async (device: PushDevice, form: HTMLFormElement) => {
    const values = new FormData(form);
    const labelValue = values.get("label");
    if (typeof labelValue !== "string") return;
    const label = labelValue.trim();
    const showNames = values.has("show_names");
    const events = pushEvents.filter((kind) => values.has(kind));
    const changes = {
      ...(label !== device.label ? { label } : {}),
      ...(showNames !== device.show_names ? { show_names: showNames } : {}),
      ...(events.length !== device.events.length || events.some((kind) => !device.events.includes(kind)) ? { events } : {}),
    };
    if (Object.keys(changes).length === 0) return;

    setBusy(true);
    setError(false);
    try {
      const result = await pushService.update(device.id, changes);
      if (result.error) setError(true);
      else setRevision((value) => value + 1);
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (device: PushDevice) => {
    setBusy(true);
    setError(false);
    try {
      const result = await pushService.remove(device.id);
      if (result.error) {
        setError(true);
        return;
      }
      if (device.current) {
        // The server has already revoked delivery even if the browser cleanup fails.
        await unsubscribeCurrentPush().catch(() => {});
        setLocalSubscription(null);
        sessionStorage.removeItem(pendingRegistrationKey);
        setRegistrationPending(false);
      }
      setRevision((value) => value + 1);
    } finally {
      setBusy(false);
    }
  };

  const canActivate = capability === "ready" && (!current || localSubscription === null || registrationPending);
  const disabled = busy || loading;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Bell className="size-4" aria-hidden="true" />
          {t("profile.push.title")}
        </CardTitle>
        <CardDescription>{t("profile.push.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {capability !== "ready" && (
          <p className="text-sm text-muted-foreground" role="status">{t(`profile.push.capability.${capability}`)}</p>
        )}
        {canActivate && (
          <Button disabled={disabled || !registration} onClick={() => { void activate(); }}>
            {t(current ? "profile.push.reconnect" : "profile.push.activate")}
          </Button>
        )}
        {error && (
          <div className="flex flex-wrap items-center gap-3" role="alert">
            <p className="text-sm text-destructive">{t("profile.push.error")}</p>
            <Button variant="outline" size="sm" disabled={disabled} onClick={() => { setRevision((value) => value + 1); }}>
              {t("profile.push.retry")}
            </Button>
          </div>
        )}
        {config?.devices.length === 0 && (
          <p className="text-sm text-muted-foreground">{t("profile.push.empty")}</p>
        )}
        {config?.devices.map((device) => (
          <form
            key={JSON.stringify(device)}
            className="space-y-4 rounded-lg border p-4"
            aria-label={device.label}
            onSubmit={(event: FormEvent<HTMLFormElement>) => {
              event.preventDefault();
              void updateDevice(device, event.currentTarget);
            }}
          >
            <fieldset disabled={disabled} className="space-y-3">
              <legend className="mb-2 text-sm font-medium">
                {device.label}{device.current && ` · ${t("profile.push.current")}`}
              </legend>
              <p className="text-xs text-muted-foreground">
                {t("profile.push.lastSeen", { date: new Date(device.last_seen_at).toLocaleString(i18n.language) })}
              </p>
              <label className="block space-y-1 text-sm">
                <span>{t("profile.push.label")}</span>
                <Input name="label" maxLength={80} required defaultValue={device.label} />
              </label>
              <fieldset className="flex flex-wrap gap-x-4 gap-y-2 text-sm">
                <legend className="mb-1 font-medium">{t("profile.push.events.title")}</legend>
                {pushEvents.map((kind) => (
                  <label key={kind} className="inline-flex items-center gap-2">
                    <input type="checkbox" name={kind} defaultChecked={device.events.includes(kind)} />
                    {t(`profile.push.events.${kind}`)}
                  </label>
                ))}
              </fieldset>
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" name="show_names" defaultChecked={device.show_names} />
                {t("profile.push.showNames")}
              </label>
              <p className="text-xs text-muted-foreground">{t("profile.push.privacy")}</p>
              <div className="flex flex-wrap gap-2">
                <Button type="submit" size="sm">{t("profile.push.save")}</Button>
                <Button type="button" variant="outline" size="sm" onClick={() => { void revoke(device); }}>
                  <BellOff className="size-4" aria-hidden="true" />
                  {t("profile.push.revoke")}
                </Button>
              </div>
            </fieldset>
          </form>
        ))}
      </CardContent>
    </Card>
  );
}
