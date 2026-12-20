import React, { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, Monitor, Moon, Palette, Sun } from 'lucide-react';
import type { Appearance } from '../pages/Settings';

interface AppearanceDropdownProps {
  value: Appearance;
  onChange: (value: Appearance) => void;
  /** An app colour is in use. The trigger then reads "Palette"; it is not a choice in the list. */
  paletteActive?: boolean;
}

const options = [
  { value: 'system', label: 'System default', Icon: Monitor },
  { value: 'light', label: 'Light', Icon: Sun },
  { value: 'dark', label: 'Dark', Icon: Moon },
] as const;

export const AppearanceDropdown: React.FC<AppearanceDropdownProps> = ({ value, onChange, paletteActive = false }) => {
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(() => options.findIndex((option) => option.value === value));
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const selectedIndex = Math.max(0, options.findIndex((option) => option.value === value));
  const selected = paletteActive ? { label: 'Palette', Icon: Palette } : options[selectedIndex];
  const isSelected = (optionValue: Appearance) => !paletteActive && value === optionValue;

  useEffect(() => {
    if (open) optionRefs.current[activeIndex]?.focus();
  }, [open, activeIndex]);

  useEffect(() => {
    if (!open) return;
    const closeOnOutsidePointer = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener('pointerdown', closeOnOutsidePointer);
    return () => document.removeEventListener('pointerdown', closeOnOutsidePointer);
  }, [open]);

  const openAt = (index: number) => {
    setActiveIndex(index);
    setOpen(true);
  };

  const choose = (index: number) => {
    onChange(options[index].value);
    setActiveIndex(index);
    setOpen(false);
    triggerRef.current?.focus();
  };

  const moveFocus = (index: number) => {
    const next = (index + options.length) % options.length;
    setActiveIndex(next);
    optionRefs.current[next]?.focus();
  };

  const onTriggerKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      openAt(selectedIndex);
    }
    if (event.key === 'Escape') setOpen(false);
  };

  const onOptionKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveFocus(index + 1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveFocus(index - 1);
    } else if (event.key === 'Home') {
      event.preventDefault();
      moveFocus(0);
    } else if (event.key === 'End') {
      event.preventDefault();
      moveFocus(options.length - 1);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      setOpen(false);
      triggerRef.current?.focus();
    } else if (event.key === 'Tab') {
      setOpen(false);
    }
  };

  const SelectedIcon = selected.Icon;

  return (
    <div className="appearance-dropdown" ref={rootRef}>
      <button
        ref={triggerRef}
        type="button"
        className="appearance-trigger"
        aria-label={`Appearance: ${selected.label}`}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? "appearance-options" : undefined}
        onClick={() => (open ? setOpen(false) : openAt(selectedIndex))}
        onKeyDown={onTriggerKeyDown}
      >
        <span className="appearance-trigger-icon"><SelectedIcon size={17} aria-hidden="true" /></span>
        <span className="appearance-trigger-label">{selected.label}</span>
        <ChevronDown className={`appearance-chevron ${open ? 'open' : ''}`} size={16} aria-hidden="true" />
      </button>
      {open && (
        <div className="appearance-menu" id="appearance-options" role="listbox" aria-label="Appearance options">
          {options.map(({ value: optionValue, label, Icon }, index) => (
            <button
              key={optionValue}
              ref={(element) => { optionRefs.current[index] = element; }}
              type="button"
              className="appearance-option"
              role="option"
              aria-selected={isSelected(optionValue)}
              tabIndex={activeIndex === index ? 0 : -1}
              onFocus={() => setActiveIndex(index)}
              onClick={() => choose(index)}
              onKeyDown={(event) => onOptionKeyDown(event, index)}
            >
              <Icon size={17} strokeWidth={1.9} aria-hidden="true" />
              <span>{label}</span>
              {isSelected(optionValue) && <Check className="appearance-option-check" size={16} aria-hidden="true" />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
