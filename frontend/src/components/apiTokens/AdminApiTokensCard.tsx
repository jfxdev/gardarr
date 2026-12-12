import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { KeyRound } from "lucide-react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { apiTokenService } from "@/services/apiTokens";
import type { ApiToken } from "@/types/apiToken";
import { ApiTokenList } from "./ApiTokenList";

/** Admin view of every user's active API tokens */
export function AdminApiTokensCard() {
  const { t } = useTranslation();
  const [tokens, setTokens] = useState<ApiToken[]>([]);
  const [isLoading, setIsLoading] = useState(true);

  const loadTokens = useCallback(async () => {
    const response = await apiTokenService.listAllTokens();
    if (response.error) {
      toast.error(t("profile.apiTokens.loadError"));
    } else {
      setTokens(response.data ?? []);
    }
    setIsLoading(false);
  }, [t]);

  useEffect(() => {
    void loadTokens();
  }, [loadTokens]);

  const handleRevoke = async (token: ApiToken) => {
    const response = await apiTokenService.revokeAnyToken(token.id);
    if (response.error) {
      toast.error(t("profile.apiTokens.revokeError"));
      return;
    }
    setTokens((current) => current.filter((item) => item.id !== token.id));
    toast.success(t("profile.apiTokens.revokeSuccess"));
  };

  return (
    <Card className="max-w-3xl">
      <CardHeader>
        <div className="flex items-center gap-2">
          <KeyRound className="h-5 w-5 text-primary" />
          <CardTitle>{t("settings.apiTokens.title")}</CardTitle>
        </div>
        <CardDescription>{t("settings.apiTokens.description")}</CardDescription>
      </CardHeader>
      <CardContent>
        <ApiTokenList
          tokens={tokens}
          isLoading={isLoading}
          emptyMessage={t("settings.apiTokens.empty")}
          showOwner
          onRevoke={handleRevoke}
        />
      </CardContent>
    </Card>
  );
}
