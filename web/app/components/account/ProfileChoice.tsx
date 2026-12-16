import { ChevronDown, Undo2, X } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useLanguage } from "~/lib/client/usecase/localization";
import { matchingChoices, profileChoices, searchKey, type ProfileField } from "~/lib/client/usecase/profileChoices";
import { profileText } from "~/lib/client/usecase/profileText";
import "~/styles/profile.css";

type Props = { name: ProfileField; label: string; initial?: string };

export function ProfileChoice({ name, label, initial = "" }: Props) {
  const { language } = useLanguage();
  const text = profileText[language];
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [value, setValue] = useState(initial);
  const [previous, setPrevious] = useState(initial);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState(false);
  const [details, setDetails] = useState(false);
  const [above, setAbove] = useState(false);
  const [index, setIndex] = useState(-1);
  const choices = useMemo(() => profileChoices(name, language, initial), [name, language, initial]);
  const selected = choices.find(choice => choice.value === value);
  const query = editing ? searchKey(value) : "";
  const matches = matchingChoices(choices, name, query, details);
  const active = matches[index];
  const invalid = value !== "" && !selected;

  useEffect(() => {
    input.current?.setCustomValidity(invalid ? text.invalid : "");
  }, [invalid, text.invalid]);
  useEffect(() => {
    if (open && active) document.getElementById(id + "-option-" + index)?.scrollIntoView({ block: "nearest" });
  }, [open, active, id, index]);

  function show() {
    const box = input.current!.getBoundingClientRect();
    setAbove(window.innerHeight - box.bottom < 245 && box.top > 245);
    setOpen(true);
    setEditing(invalid);
    setIndex(selected ? matchingChoices(choices, name, "", details).indexOf(selected) : -1);
  }

  function choose(next: string) {
    setValue(next);
    setPrevious(next);
    setEditing(false);
    setOpen(false);
  }

  return (
    <div className="profile-choice">
      <label htmlFor={id}>{label}</label>
      <div className="choice-input">
        <ChevronDown size={18} aria-hidden />
        <input ref={input} id={id} name={name} value={value} placeholder={text[name]}
          autoComplete="off" autoCapitalize="none" spellCheck={false}
          role="combobox" aria-autocomplete="list" aria-expanded={open}
          aria-controls={open ? id + "-options" : undefined} aria-describedby={id + "-detail"}
          aria-activedescendant={open && active ? id + "-option-" + index : undefined}
          aria-invalid={!open && invalid}
          onClick={event => {
            if (selected) event.currentTarget.select();
            show();
          }}
          onFocus={event => {
            if (selected) event.currentTarget.select();
          }}
          onBlur={() => {
            if (!invalid) setPrevious(value);
            setOpen(false);
          }}
          onChange={event => {
            setValue(event.currentTarget.value);
            if (!open) show();
            setEditing(true);
            setIndex(-1);
          }}
          onKeyDown={event => {
            if (event.nativeEvent.isComposing) return;
            if (event.key === "Escape") {
              event.preventDefault();
              choose(previous);
            } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
              event.preventDefault();
              if (!open) show();
              if (matches.length && (!selected || open)) {
                const start = open ? index : -1;
                setIndex(event.key === "ArrowDown" ? Math.min(start + 1, matches.length - 1) :
                  start < 0 ? matches.length - 1 : Math.max(start - 1, 0));
              }
            } else if (event.key === "Enter" && open) {
              event.preventDefault();
              const choice = active ?? selected ?? (invalid ? matches[0] : undefined);
              if (choice) choose(choice.value);
              else setOpen(false);
            }
          }} />
        {name === "locale" && value && (
          <button type="button" className="plain choice-reset" aria-label={editing && value !== previous ? text.cancel : text.clear}
            onMouseDown={event => event.preventDefault()}
            onClick={() => {
              choose(editing && value !== previous ? previous : "");
              input.current?.focus();
            }}>
            {editing && value !== previous ? <Undo2 size={18} aria-hidden /> : <X size={18} aria-hidden />}
          </button>
        )}
        {open && <ul className={above ? "above" : ""} id={id + "-options"} role="listbox" aria-label={text[name]}
          onMouseDown={event => event.preventDefault()}>
          {matches.length === 0 && <li role="option" aria-disabled="true">{text.none}</li>}
          {matches.map(({ value, label }, i) =>
            <li key={value} role="option" id={id + "-option-" + i} aria-selected={index === i}
              onClick={() => choose(value)}>
              <span>{name === "locale" ? label : value.replaceAll("_", " ")}</span>
              <small>{name === "locale" ? value : label}</small>
            </li>)}
        </ul>}
      </div>
      <small id={id + "-detail"} aria-live="polite">{selected?.label ?? (invalid && !open ? text.invalid : "")}</small>
      {name === "locale" && (
        <label className="choice-details">
          <input type="checkbox" checked={details} onChange={event => {
            setDetails(event.currentTarget.checked);
            setIndex(-1);
          }} />
          {text.variants}
        </label>
      )}
    </div>
  );
}
