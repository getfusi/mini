import { useEffect, useState } from "preact/hooks";

export type CopyResult = "none" | "copied" | "refused";

const COPIED_MS = 2000;

export function useCopy(text: string): readonly [CopyResult, () => void] {
  const [result, setResult] = useState<CopyResult>("none");
  useEffect(() => {
    if (result !== "copied") return undefined;
    const timer = setTimeout(() => setResult("none"), COPIED_MS);
    return () => clearTimeout(timer);
  }, [result]);
  const copy = async (): Promise<void> => {
    try {
      await navigator.clipboard.writeText(text);
      setResult("copied");
    } catch {
      setResult("refused");
    }
  };
  return [result, () => void copy()];
}
