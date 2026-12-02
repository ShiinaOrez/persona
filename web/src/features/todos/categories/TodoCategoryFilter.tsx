import { t } from "../../../i18n";
import { cx, Menu, useMenu } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import type { MenuItem } from "../../../ui/menu-model";
import { categoryLabel, type TodoCategory } from "./todo-categories";

export function TodoCategoryFilter({ categories, value, onChange }: {
  categories: readonly TodoCategory[];
  value: string | null;
  onChange: (value: string | null) => void;
}) {
  const menu = useMenu();
  const all = t("todo-categories.all");
  const label = value === null ? all : categoryLabel(value, categories);
  const items: MenuItem[] = [
    { key: "all", label: all, checked: value === null, radio: true, onSelect: () => onChange(null) },
    ...categories.map(({ id, name }): MenuItem => ({ key: id, label: name, checked: value === id, radio: true, onSelect: () => onChange(id) })),
    { key: "none", label: t("todo-categories.uncategorized"), checked: value === "", radio: true, onSelect: () => onChange("") },
  ];
  return (
    <div className="min-w-0">
      <button
        type="button"
        aria-label={t("todo-categories.filter_label", { name: label })}
        aria-haspopup="menu"
        aria-expanded={!!menu.anchor}
        onClick={menu.open}
        className={cx(
          "touch-hit inline-flex h-8 max-w-full items-center gap-1.5 rounded-control px-2.5 text-submeta font-medium shadow-hairline focus-visible:outline-2 focus-visible:outline-accent",
          value === null ? "bg-inset text-ink-2 hover:bg-hover" : "bg-hover text-ink",
        )}
      >
        <Icon name="tag" size={12} className="shrink-0" />
        <span className="truncate">{label}</span>
        <Icon name="chevron" size={10} className="shrink-0 opacity-60" />
      </button>
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} items={items} />}
    </div>
  );
}
