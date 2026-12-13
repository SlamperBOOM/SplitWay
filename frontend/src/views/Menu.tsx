import { useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";

interface Item {
  label: string;
  onSelect: () => void;
  disabled?: boolean;
}

/** Render outside scrolling panels and sticky table headers. */
export function Menu({ id, label, name, items, className = "secondary" }: { id?: string; label: ReactNode; name?: string; items: Item[]; className?: string }) {
  const [open, setOpen] = useState(false);
  const menuId = useId();
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const startAtEnd = useRef(false);
  const entries = () => [...(list.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [])];

  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) button.current?.focus({ preventScroll: true });
  };

  useLayoutEffect(() => {
    const trigger = button.current;
    const menu = list.current;
    if (!open || !trigger || !menu) return;

    const place = () => {
      const rect = trigger.getBoundingClientRect();
      if (!rect.width || !rect.height) {
        setOpen(false);
        return;
      }
      const edge = 8, gap = 4;
      const below = window.innerHeight - rect.bottom - gap - edge;
      const above = rect.top - gap - edge;
      const up = menu.scrollHeight + 2 > below && above > below;
      menu.style.maxHeight = Math.max(0, up ? above : below) + "px";
      menu.style.top = (up ? rect.top - gap - menu.offsetHeight : rect.bottom + gap) + "px";
      menu.style.left = Math.max(edge, Math.min(rect.right - menu.offsetWidth, window.innerWidth - edge - menu.offsetWidth)) + "px";
    };
    place();
    const first = entries().at(startAtEnd.current ? -1 : 0);
    (first ?? menu).focus({ preventScroll: true });
    first?.scrollIntoView({ block: "nearest" });

    const outside = (e: Event) => {
      if (e.target instanceof Node && !trigger.contains(e.target) && !menu.contains(e.target)) setOpen(false);
    };
    // A scroll inside a long menu belongs to the menu itself.
    const scroll = (e: Event) => {
      if (e.target !== menu) close(menu.contains(document.activeElement));
    };
    const observer = new ResizeObserver(place);
    observer.observe(menu);
    observer.observe(trigger);
    const panel = trigger.closest(".panel");
    if (panel) observer.observe(panel);
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("focusin", outside, true);
    document.addEventListener("scroll", scroll, true);
    window.addEventListener("resize", place);
    return () => {
      observer.disconnect();
      document.removeEventListener("pointerdown", outside, true);
      document.removeEventListener("focusin", outside, true);
      document.removeEventListener("scroll", scroll, true);
      window.removeEventListener("resize", place);
    };
  }, [open]);

  const keys = (e: KeyboardEvent) => {
    const all = entries();
    const i = all.indexOf(document.activeElement as HTMLButtonElement);
    const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: all.length - 1 }[e.key];
    if (e.key === "Escape" || e.key === "Tab") {
      // Tab continues from the trigger in the original document order.
      if (e.key === "Escape") e.preventDefault();
      e.stopPropagation();
      close(true);
    } else if (to !== undefined && all.length) {
      e.preventDefault();
      all[(to + all.length) % all.length].focus();
    }
  };

  return (
    <div className="menu">
      <button
        ref={button}
        id={id ?? menuId + "-button"}
        type="button"
        className={className}
        aria-label={name}
        aria-haspopup="menu"
        aria-controls={open ? menuId : undefined}
        aria-expanded={open}
        onClick={() => {
          startAtEnd.current = false;
          setOpen(!open);
        }}
        onKeyDown={(e) => {
          if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
          e.preventDefault();
          startAtEnd.current = e.key === "ArrowUp";
          setOpen(true);
        }}
      >
        {label}
      </button>
      {open && createPortal(
        <div className="menu-list" role="menu" id={menuId} aria-labelledby={id ?? menuId + "-button"} tabIndex={-1} ref={list} onKeyDown={keys}>
          {items.map((it) => (
            <button
              key={it.label}
              type="button"
              role="menuitem"
              tabIndex={-1}
              disabled={it.disabled}
              onClick={() => {
                close(true);
                it.onSelect();
              }}
            >
              {it.label}
            </button>
          ))}
        </div>,
        document.body,
      )}
    </div>
  );
}
