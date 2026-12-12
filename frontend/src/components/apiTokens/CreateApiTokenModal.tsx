import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { CalendarIcon, Check, Copy, KeyRound } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Calendar } from "@/components/ui/calendar";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useCopyToClipboard } from "@/hooks/useCopyToClipboard";
import { apiTokenService } from "@/services/apiTokens";
import type { ApiTokenScope, CreatedApiToken } from "@/types/apiToken";
import { boundsFromServer, expirationBounds, toExpiresOn } from "./expiration";

interface CreateApiTokenModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (token: CreatedApiToken) => void;
}

const SCOPES: ApiTokenScope[] = ["read", "write"];

export function CreateApiTokenModal({ open, onOpenChange, onCreated }: CreateApiTokenModalProps) {
  const { t, i18n } = useTranslation();
  const [bounds, setBounds] = useState(expirationBounds);
  const [name, setName] = useState("");
  const [scope, setScope] = useState<ApiTokenScope>("read");
  const [expiresOn, setExpiresOn] = useState<Date>(bounds.defaultDate);
  const [calendarOpen, setCalendarOpen] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [created, setCreated] = useState<CreatedApiToken | null>(null);
  const { copiedField, copyToClipboard } = useCopyToClipboard();

  const [boundsReady, setBoundsReady] = useState(false);

  useEffect(() => {
    if (!open) return;
    const fallback = expirationBounds();
    setBounds(fallback);
    setExpiresOn(fallback.defaultDate);
    setBoundsReady(false);
    setName("");
    setScope("read");
    setCreated(null);

    // Prefer the server's dates: the browser may be in another timezone than
    // the application and propose a day the API rejects.
    let cancelled = false;
    void apiTokenService.getExpirationBounds().then((response) => {
      if (cancelled) return;
      if (response.data) {
        const server = boundsFromServer(response.data);
        setBounds(server);
        setExpiresOn(server.defaultDate);
      }
      setBoundsReady(true);
    });
    return () => { cancelled = true; };
  }, [open]);

  // Closing while the request is in flight would lose the token secret
  const handleOpenChange = (next: boolean) => {
    if (!submitting) onOpenChange(next);
  };

  const handleCopy = async (text: string, field: string) => {
    if (!(await copyToClipboard(text, field))) {
      toast.error(t("profile.apiTokens.copyError"));
    }
  };

  const mcpCommand = created
    ? `claude mcp add --transport http gardarr ${window.location.origin}/v1/mcp --header "Authorization: Bearer ${created.token}"`
    : "";

  const handleSubmit = async () => {
    if (!name.trim()) {
      return;
    }
    setSubmitting(true);
    const response = await apiTokenService.createToken({
      name: name.trim(),
      scope,
      expires_on: toExpiresOn(expiresOn),
    });
    setSubmitting(false);

    if (response.error || !response.data) {
      toast.error(response.error || t("profile.apiTokens.createError"));
      return;
    }
    setCreated(response.data);
    onCreated(response.data);
    toast.success(t("profile.apiTokens.createSuccess"));
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="w-[calc(100%-2rem)] sm:w-full max-w-lg">
        <DialogHeader>
          <div className="flex items-center gap-3">
            <div className="h-10 w-10 rounded-full bg-primary/10 flex items-center justify-center flex-shrink-0">
              <KeyRound className="h-5 w-5 text-primary" />
            </div>
            <div>
              <DialogTitle>
                {created ? t("profile.apiTokens.createdTitle") : t("profile.apiTokens.createTitle")}
              </DialogTitle>
              <DialogDescription>
                {created ? t("profile.apiTokens.createdDescription") : t("profile.apiTokens.createDescription")}
              </DialogDescription>
            </div>
          </div>
        </DialogHeader>

        {created ? (
          <div className="space-y-5">
            <div className="flex items-center gap-2">
              <Input readOnly value={created.token} className="font-mono text-xs" aria-label={t("profile.apiTokens.title")} />
              <Button type="button" variant="outline" size="sm" onClick={() => { void handleCopy(created.token, "token"); }}>
                {copiedField === "token" ? <Check className="h-4 w-4 mr-1" /> : <Copy className="h-4 w-4 mr-1" />}
                {copiedField === "token" ? t("profile.apiTokens.copied") : t("profile.apiTokens.copy")}
              </Button>
            </div>
            <div className="space-y-1.5">
              <p className="text-sm font-medium">{t("profile.apiTokens.mcpTitle")}</p>
              <p className="text-xs text-muted-foreground">{t("profile.apiTokens.mcpDescription")}</p>
              <div className="relative">
                <pre className="rounded-md bg-muted p-3 pr-10 text-xs whitespace-pre-wrap break-all">{mcpCommand}</pre>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="absolute top-1 right-1 h-7 w-7"
                  onClick={() => { void handleCopy(mcpCommand, "mcp"); }}
                  aria-label={t("profile.apiTokens.copy")}
                >
                  {copiedField === "mcp" ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
                </Button>
              </div>
            </div>
          </div>
        ) : (
          <div className="space-y-5">
            <div className="space-y-1.5">
              <Label htmlFor="api-token-name" className="text-sm">{t("profile.apiTokens.name")} *</Label>
              <Input
                id="api-token-name"
                placeholder={t("profile.apiTokens.namePlaceholder")}
                value={name}
                maxLength={100}
                onChange={(e) => { setName(e.target.value); }}
                className="h-9"
              />
            </div>

            <div className="space-y-1.5">
              <Label className="text-sm">{t("profile.apiTokens.scope")}</Label>
              <div className="grid grid-cols-2 gap-2">
                {SCOPES.map((value) => (
                  <Button
                    key={value}
                    type="button"
                    variant={scope === value ? "default" : "outline"}
                    aria-pressed={scope === value}
                    onClick={() => { setScope(value); }}
                  >
                    {t(`profile.apiTokens.scopes.${value}`)}
                  </Button>
                ))}
              </div>
              <p className="text-xs text-muted-foreground">{t(`profile.apiTokens.scopeHelp.${scope}`)}</p>
            </div>

            <div className="space-y-1.5">
              <Label className="text-sm">{t("profile.apiTokens.expiresOn")}</Label>
              <Popover open={calendarOpen} onOpenChange={setCalendarOpen}>
                <PopoverTrigger asChild>
                  <Button type="button" variant="outline" className="w-full justify-start font-normal" disabled={!boundsReady}>
                    <CalendarIcon className="h-4 w-4 mr-2" />
                    {expiresOn.toLocaleDateString(i18n.language, { year: "numeric", month: "long", day: "numeric" })}
                  </Button>
                </PopoverTrigger>
                <PopoverContent className="w-auto p-0" align="start">
                  <Calendar
                    mode="single"
                    required
                    selected={expiresOn}
                    defaultMonth={expiresOn}
                    startMonth={bounds.min}
                    endMonth={bounds.max}
                    captionLayout="dropdown"
                    disabled={{ before: bounds.min, after: bounds.max }}
                    onSelect={(date) => {
                      if (date) {
                        setExpiresOn(date);
                        setCalendarOpen(false);
                      }
                    }}
                  />
                </PopoverContent>
              </Popover>
              <p className="text-xs text-muted-foreground">{t("profile.apiTokens.expirationHelp")}</p>
            </div>
          </div>
        )}

        <DialogFooter className="pt-4 border-t">
          {created ? (
            <Button onClick={() => { onOpenChange(false); }}>{t("profile.apiTokens.done")}</Button>
          ) : (
            <>
              <Button type="button" variant="outline" onClick={() => { onOpenChange(false); }} disabled={submitting}>
                {t("common.cancel")}
              </Button>
              <Button onClick={() => { void handleSubmit(); }} disabled={submitting || !boundsReady || !name.trim()}>
                <KeyRound className="h-4 w-4 mr-2" />
                {submitting ? t("profile.apiTokens.creating") : t("profile.apiTokens.create")}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
