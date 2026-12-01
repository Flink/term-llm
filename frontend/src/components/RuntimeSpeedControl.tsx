import { FAST_TIER, ULTRAFAST_TIER, type SpeedTier } from '../domain/runtime';

const STANDARD = { id: '', name: 'Standard', description: 'Normal speed and usage.' };
const SPEED_MARK: Record<string, string> = {
  '': '1×',
  [FAST_TIER]: '2×',
  [ULTRAFAST_TIER]: 'fastest',
};

export function RuntimeSpeedControl({
  id,
  tiers,
  selected,
  onSelect,
}: {
  id: string;
  tiers: SpeedTier[];
  selected: string;
  onSelect: (tier: string) => void;
}) {
  const hintID = `${id}-speed-hint`;
  if (!tiers.length) return null;
  if (tiers.length === 1 && tiers[0].id === FAST_TIER) {
    const fast = tiers[0];
    return (
      <div class="runtime-popover-fast-row">
        <div>
          <div class="runtime-popover-label">{fast.name}</div>
          <div id={hintID} class="runtime-popover-fast-hint">
            {fast.description.trim() || 'Use priority processing for this model'}
          </div>
        </div>
        <button
          type="button"
          role="switch"
          class="runtime-popover-fast-toggle"
          aria-label={`${fast.name} mode`}
          aria-describedby={hintID}
          aria-checked={selected === fast.id}
          onClick={() => onSelect(selected === fast.id ? '' : fast.id)}
        >
          <span aria-hidden="true" />
        </button>
      </div>
    );
  }
  const noticeID = `${id}-speed-flexible`;
  const options = [STANDARD, ...tiers];
  const description = options.find(({ id: tier }) => tier === selected)?.description.trim();
  return (
    <div>
      <div class="speed-label">
        <span class="runtime-popover-label" id={`${id}-speed-label`}>
          Speed
        </span>
        {selected && <small id={noticeID}>uses more of your plan</small>}
      </div>
      <div
        class="speed-segments"
        role="radiogroup"
        aria-labelledby={`${id}-speed-label`}
        aria-describedby={
          [description && hintID, selected && noticeID].filter(Boolean).join(' ') || undefined
        }
      >
        {options.map(({ id: tier, name }) => (
          <label class="speed-option" data-speed={tier} key={tier}>
            <input
              type="radio"
              name={`${id}-speed`}
              aria-label={name}
              checked={tier === selected}
              onChange={() => onSelect(tier)}
            />
            <span>
              {name}
              {Object.hasOwn(SPEED_MARK, tier) && (
                <small aria-hidden="true">{SPEED_MARK[tier]}</small>
              )}
            </span>
          </label>
        ))}
      </div>
      <div id={description ? hintID : undefined} class="speed-description">
        {description}
      </div>
    </div>
  );
}
