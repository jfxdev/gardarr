import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { KeyRound, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { apiTokenService, withoutSecret } from "@/services/apiTokens";
import type { ApiToken } from "@/types/apiToken";
import { ApiTokenList } from "./ApiTokenList";
import { CreateApiTokenModal } from "./CreateApiTokenModal";

export function ApiTokensTab() {
  const { t } = useTranslation();
  const [tokens, setTokens] = useState<ApiToken[]>([]);
  const [isLoading, setIsLoading] = useState(true);
  const [createOpen, setCreateOpen] = useState(false);

  const loadTokens = useCallback(async () => {
    const response = await apiTokenService.listTokens();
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
    const response = await apiTokenService.revokeToken(token.id);
    if (response.error) {
      toast.error(t("profile.apiTokens.revokeError"));
      return;
    }
    setTokens((current) => current.filter((item) => item.id !== token.id));
    toast.success(t("profile.apiTokens.revokeSuccess"));
  };

  return (
    <Card>
      <CardHeader>
        <div className="flex items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <div className="h-10 w-10 rounded-full bg-primary/10 flex items-center justify-center flex-shrink-0">
              <KeyRound className="h-5 w-5 text-primary" />
            </div>
            <div>
              <CardTitle>{t("profile.apiTokens.title")}</CardTitle>
              <CardDescription>{t("profile.apiTokens.description")}</CardDescription>
            </div>
          </div>
          {/* Creating while the initial list is loading could be overwritten by the older response */}
          <Button size="sm" onClick={() => { setCreateOpen(true); }} disabled={isLoading}>
            <Plus className="h-4 w-4 mr-2" />
            {t("profile.apiTokens.create")}
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        <ApiTokenList
          tokens={tokens}
          isLoading={isLoading}
          emptyMessage={t("profile.apiTokens.empty")}
          onRevoke={handleRevoke}
        />
      </CardContent>

      <CreateApiTokenModal
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(created) => {
          const token = withoutSecret(created);
          setTokens((current) => [token, ...current.filter((item) => item.id !== token.id)]);
        }}
      />
    </Card>
  );
}
