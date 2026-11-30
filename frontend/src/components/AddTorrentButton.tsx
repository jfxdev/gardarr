import type { ComponentProps } from "react";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";

export function AddTorrentButton({ children, ...props }: ComponentProps<typeof Button>) {
  return (
    <Button {...props}>
      <Plus aria-hidden="true" />
      {children}
    </Button>
  );
}
