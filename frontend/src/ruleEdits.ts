import type { Rule, RuleList } from "./api";

export const ruleKey = (r: Rule) =>
  `${r.kind}:${r.kind === "app" && r.value.startsWith("/") ? r.value : r.value.toLowerCase()}`;

// Both the stored list and the candidate have passed through rules.Normalize.
export function hasRule(rules: Rule[], candidate: Rule): boolean {
  const key = ruleKey(candidate);
  return rules.some((r) => ruleKey(r) === key);
}

// A queued edit uses the service response to its predecessor, even before
// React renders that snapshot. After a conflict, discard dependent edits.
export class RuleEdits {
  private pending = new Map<string, Promise<RuleList | undefined>>();

  async enqueue(list: RuleList, edit: (current: Rule[]) => Rule[], save: (list: RuleList) => Promise<RuleList>) {
    const previous = this.pending.get(list.id) ?? Promise.resolve(list);
    const next = previous.then(
      (base) => base && save({ ...base, rules: edit(base.rules) }),
      () => undefined,
    );
    this.pending.set(list.id, next);
    try {
      return await next;
    } finally {
      if (this.pending.get(list.id) === next) this.pending.delete(list.id);
    }
  }
}
