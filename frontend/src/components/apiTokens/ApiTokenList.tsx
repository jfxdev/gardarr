import { useState } from "react";
import { useTranslation } from "react-i18next";
import { KeyRound, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { ApiToken } from "@/types/apiToken";

interface ApiTokenListProps {
  tokens: ApiToken[];
  isLoading: boolean;
  emptyMessage: string;
  showOwner?: boolean;
  onRevoke: (token: ApiToken) => Promise<void>;
}

export function ApiTokenList({ tokens, isLoading, emptyMessage, showOwner = false, onRevoke }: ApiTokenListProps) {
  const { t, i18n } = useTranslation();
  const [revoking, setRevoking] = useState<ApiToken | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const formatDate = (value: string) =>
    new Date(value).toLocaleString(i18n.language, {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
    });

  const handleConfirm = async () => {
    if (!revoking) return;
    setSubmitting(true);
    await onRevoke(revoking);
    setSubmitting(false);
    setRevoking(null);
  };

  if (isLoading) {
    return (
      <div className="text-center py-8">
        <div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary mx-auto"></div>
        <p className="text-sm text-muted-foreground mt-2">{t("common.loading")}</p>
      </div>
    );
  }

  if (tokens.length === 0) {
    return <p className="text-center text-muted-foreground py-8">{emptyMessage}</p>;
  }

  return (
    <>
      <div className="space-y-4">
        {tokens.map((token, index) => (
          <div key={token.id}>
            <div className="flex items-start justify-between gap-4">
              <div className="flex-1 min-w-0 space-y-2">
                <div className="flex flex-wrap items-center gap-2">
                  <KeyRound className="h-4 w-4 text-muted-foreground" />
                  <span className="font-medium truncate">{token.name}</span>
                  <code className="text-xs text-muted-foreground">{token.prefix}…</code>
                  <Badge variant={token.scope === "write" ? "default" : "secondary"}>
                    {t(`profile.apiTokens.scopes.${token.scope}`)}
                  </Badge>
                  {token.expired && <Badge variant="destructive">{t("profile.apiTokens.expired")}</Badge>}
                </div>
                <div className="text-sm text-muted-foreground space-y-1">
                  {showOwner && token.owner && (
                    <p>
                      {t("settings.apiTokens.owner")}: {token.owner.username || token.owner.email}
                    </p>
                  )}
                  <p>{t("profile.apiTokens.created")}: {formatDate(token.created_at)}</p>
                  <p>
                    {t("profile.apiTokens.lastUsed")}:{" "}
                    {token.last_used_at
                      ? `${formatDate(token.last_used_at)}${token.last_used_ip ? ` • ${token.last_used_ip}` : ""}`
                      : t("profile.apiTokens.neverUsed")}
                  </p>
                  <p>{t("profile.apiTokens.expires")}: {formatDate(token.expires_at)}</p>
                </div>
              </div>
              <Button variant="outline" size="sm" onClick={() => { setRevoking(token); }}>
                <Trash2 className="h-4 w-4 mr-2" />
                {t("profile.apiTokens.revoke")}
              </Button>
            </div>
            {index < tokens.length - 1 && <Separator className="mt-4" />}
          </div>
        ))}
      </div>

      <Dialog open={revoking !== null} onOpenChange={(open) => { if (!open && !submitting) setRevoking(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("profile.apiTokens.confirmRevokeTitle")}</DialogTitle>
            <DialogDescription>
              {t("profile.apiTokens.confirmRevokeDescription", { name: revoking?.name ?? "" })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => { setRevoking(null); }} disabled={submitting}>
              {t("common.cancel")}
            </Button>
            <Button variant="destructive" onClick={() => { void handleConfirm(); }} disabled={submitting}>
              <Trash2 className="h-4 w-4 mr-2" />
              {t("profile.apiTokens.revoke")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
