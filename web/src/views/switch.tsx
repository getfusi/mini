export interface SwitchProps {
  readonly on: boolean;
  readonly label: string;
  readonly text: string;
  readonly onFlip: () => void;
  readonly tabIndex?: number;
  readonly describedBy?: string;
}

// Space flips the switch; Enter, which opens a row, is kept from flipping it by accident.
export function Switch({ on, label, text, onFlip, tabIndex = 0, describedBy }: SwitchProps) {
  return (
    <button
      type="button"
      role="switch"
      class="switch"
      tabIndex={tabIndex}
      aria-checked={on}
      aria-label={label}
      aria-describedby={describedBy}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.preventDefault();
      }}
      onClick={onFlip}
    >
      <span class="switch-track" aria-hidden="true">
        <span class="switch-thumb"></span>
      </span>
      <span class="switch-text" aria-hidden="true">
        {text}
      </span>
    </button>
  );
}
