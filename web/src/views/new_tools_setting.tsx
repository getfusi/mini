import type { ServerView } from "../api/types.ts";
import { newToolsAfter, type Edits } from "../model/permission_edits.ts";
import { Switch } from "./switch.tsx";

export interface NewToolsSettingProps {
  readonly server: ServerView;
  readonly edits: Edits;
  readonly onFlip: () => void;
}

export function NewToolsSetting({ server, edits, onFlip }: NewToolsSettingProps) {
  const on = newToolsAfter(server, edits) === "visible";
  const label = `Automatically enable new tools when ${server.name} updates the tool list`;
  const aboutID = `new-tools-${server.name}-about`;
  return (
    <div class={edits.newTools === null ? "new-tools card" : "new-tools card is-staged"}>
      <div class="new-tools-text">
        <p class="new-tools-label">
          {label}
          {edits.newTools !== null && (
            <>
              {" "}
              <span class="chip chip-staged">{on ? "will be enabled" : "will be disabled"}</span>
            </>
          )}
        </p>
        <p class="new-tools-about" id={aboutID}>
          {on ? ON_ABOUT : `Tools ${server.name} adds later stay disabled until you enable them here. ${OFF_ABOUT}`}
        </p>
      </div>
      <Switch on={on} label={label} text={on ? "Enabled" : "Disabled"} describedBy={aboutID} onFlip={onFlip} />
    </div>
  );
}

const ON_ABOUT = "MCP servers update their tools regularly. We recommend leaving this on so your agents get new tools.";
const OFF_ABOUT = "Tools enabled now stay enabled.";
