// Incomplete controls cannot be represented by a valid API payload. Keep their
// raw input with the draft object, never in the serialized config or on disk.
export interface MapRowState {
  key: string;
  value: string;
}

const pending = new WeakMap<object, Map<string, string | MapRowState[]>>();

export function pendingFields(config: object) {
  let fields = pending.get(config);
  if (!fields) {
    fields = new Map();
    pending.set(config, fields);
  }
  return fields;
}

export function removeModelFields(config: object, index: number) {
  const fields = pendingFields(config);
  const moved = new Map<string, string | MapRowState[]>();
  for (const [key, value] of fields) {
    const match = /^models\.(\d+)\.(.+)$/.exec(key);
    if (!match || Number(match[1]) < index) continue;
    fields.delete(key);
    if (Number(match[1]) > index) moved.set(`models.${Number(match[1]) - 1}.${match[2]}`, value);
  }
  for (const [key, value] of moved) fields.set(key, value);
}
