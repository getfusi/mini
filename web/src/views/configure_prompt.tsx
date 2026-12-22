import { useEffect, useState } from "preact/hooks";

type CopyResult = "none" | "copied" | "refused";

const COPIED_MS = 2000;

const ANNOUNCEMENTS: Record<CopyResult, string> = {
  none: "",
  copied: "Copied",
  refused: "Your browser blocked the copy. Click the text to select it, then copy it.",
};

export function ConfigurePrompt({ name }: { readonly name: string }) {
  const prompt = `Help me configure ${name} in mini. Follow https://mini.getfusi.com/docs/configure-server.md`;
  const [result, copy] = useCopy(prompt);
  const copied = result === "copied";
  return (
    <div class="configure-prompt">
      <p class="configure-prompt-about">{`Ask your agent to help you configure ${name}`}</p>
      <div class="command configure-prompt-box">
        <code>{prompt}</code>
        <button type="button" class="flip" onClick={copy} aria-label={copied ? undefined : "Copy prompt"}>
          {copied ? "Copied" : "Copy"}
        </button>
      </div>
      {/* Screen readers announce only changes to a live region, so it is mounted from the start. */}
      <p class={result === "refused" ? "configure-prompt-refused" : "visually-hidden"} aria-live="polite">
        {ANNOUNCEMENTS[result]}
      </p>
    </div>
  );
}

function useCopy(text: string): readonly [CopyResult, () => void] {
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
