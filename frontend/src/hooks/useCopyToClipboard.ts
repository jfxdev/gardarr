import { useEffect, useRef, useState } from "react";

export function useCopyToClipboard(resetDelayMs: number = 2000) {
  const [copiedField, setCopiedField] = useState<string | null>(null);
  const timeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (timeoutRef.current) clearTimeout(timeoutRef.current);
    };
  }, []);

  /** Copies text and reports whether it worked, so callers can show failures */
  const copyToClipboard = async (text: string, field: string): Promise<boolean> => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedField(field);
      if (timeoutRef.current) clearTimeout(timeoutRef.current);
      timeoutRef.current = setTimeout(() => { setCopiedField(null); }, resetDelayMs);
      return true;
    } catch (err) {
      console.error("Failed to copy text: ", err);
      return false;
    }
  };

  return { copiedField, copyToClipboard };
}
