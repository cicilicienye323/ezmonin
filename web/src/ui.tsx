import { createContext, useContext, useId, useState, type ReactNode } from "react";
import { LANGS, messages, type Lang, type MessageKey } from "./i18n";
import { onlyDigits } from "./forms";

type LangState = { lang: Lang; setLang: (l: Lang) => void };
export const LangContext = createContext<LangState>({ lang: "id", setLang: () => {} });

export function useT() {
  const { lang } = useContext(LangContext);
  return (key: MessageKey) => messages[lang][key];
}

export const focusRing = "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink";

export function LangSwitch() {
  const { lang, setLang } = useContext(LangContext);
  const t = useT();
  return (
    <div role="group" aria-label={t("chooseLanguage")} className="inline-flex rounded-full bg-ink/8 p-0.5">
      {LANGS.map((l) => (
        <button
          key={l}
          type="button"
          aria-pressed={lang === l}
          onClick={() => setLang(l)}
          className={`h-10 w-11 cursor-pointer rounded-full text-sm font-semibold text-on-brand aria-pressed:bg-on-brand aria-pressed:font-bold aria-pressed:text-brand ${focusRing}`}
        >
          {l.toUpperCase()}
        </button>
      ))}
    </div>
  );
}

// Brand block on top of Daftar, Masuk, and Beranda: the logo, and the language unless lang is false.
export function Topbar({ children, lang = true }: { children?: ReactNode; lang?: boolean }) {
  return (
    <header className="rounded-b-block bg-brand px-6 pt-5 pb-5 text-on-brand">
      <div className="flex h-11 items-center justify-between">
        <span className="text-logo font-extrabold">EZMonin</span>
        {lang && <LangSwitch />}
      </div>
      {children}
    </header>
  );
}

// TitleBar heads every inner Pengirim screen: a back arrow and the screen's name, on white.
export function TitleBar({ title, onBack }: { title: string; onBack: () => void }) {
  const t = useT();
  return (
    <header className="flex h-14 items-center gap-1 border-b border-panel bg-surface pr-4 pl-2">
      <button type="button" onClick={onBack} aria-label={t("back")} className={`flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-full ${focusRing}`}>
        <svg width="10" height="16" viewBox="0 0 10 16" fill="none" aria-hidden="true">
          <path d="M8 2 2 8l6 6" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </button>
      <h1 className="min-w-0 truncate text-lg font-bold">{title}</h1>
    </header>
  );
}

export function Screen({ children, nav }: { children: ReactNode; nav?: ReactNode }) {
  return (
    <div className={`mx-auto min-h-screen max-w-[390px] bg-surface text-ink ${nav ? "pb-20" : ""}`}>
      {children}
      {nav}
    </div>
  );
}

export type Tab = "home" | "recipients" | "account";

const tabIcons: Record<Tab, ReactNode> = {
  home: <path d="M4 10.5 12 4l8 6.5V20h-5.5v-5.5h-5V20H4z" />,
  recipients: (
    <>
      <circle cx="9" cy="8" r="3.5" />
      <path d="M2.5 20c.6-3.6 3.2-5.5 6.5-5.5s5.9 1.9 6.5 5.5M15.5 4.8a3.5 3.5 0 0 1 0 6.4M18 14.8c2 .7 3.2 2.4 3.5 5.2" />
    </>
  ),
  account: (
    <>
      <circle cx="12" cy="8" r="4" />
      <path d="M4.5 21c.7-4 3.6-6.5 7.5-6.5s6.8 2.5 7.5 6.5" />
    </>
  ),
};

// BottomNav switches between the three tabs: Beranda, Penerima, Akun. Inner screens do not show it.
export function BottomNav({ active, go }: { active: Tab; go: (path: string) => void }) {
  const t = useT();
  const tabs: { tab: Tab; path: string; label: string }[] = [
    { tab: "home", path: "/", label: t("navHome") },
    { tab: "recipients", path: "/penerima", label: t("recipientsTitle") },
    { tab: "account", path: "/akun", label: t("accountTitle") },
  ];
  return (
    <nav aria-label={t("navLabel")} className="fixed inset-x-0 bottom-0 mx-auto flex h-20 max-w-[390px] border-t border-panel bg-surface pt-2">
      {tabs.map(({ tab, path, label }) => (
        <a
          key={tab}
          href={path}
          aria-current={tab === active ? "page" : undefined}
          onClick={(e) => {
            e.preventDefault();
            if (tab !== active) go(path);
          }}
          className={`flex h-[52px] flex-1 flex-col items-center gap-1 text-xs ${tab === active ? "font-bold text-ink" : "font-medium text-muted"} ${focusRing}`}
        >
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={tab === active ? 2 : 1.6} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            {tabIcons[tab]}
          </svg>
          {label}
        </a>
      ))}
    </nav>
  );
}

export function Alert({ title, body }: { title: string; body: string }) {
  return (
    <div role="alert" className="flex flex-col gap-1 rounded-card bg-bad-bg px-4 py-3.5 text-bad">
      <strong className="text-[15px] font-bold">{title}</strong>
      <span className="text-sm leading-5 font-medium tracking-[0.01em]">{body}</span>
    </div>
  );
}

const helpClass = "text-sm leading-5 tracking-[0.01em]";

function Help({ id, error, help, numeric }: { id: string; error?: string; help?: string; numeric?: boolean }) {
  // Tabular digits keep "111111" readable; plain text keeps them proportional, see design-system.md.
  const digits = numeric ? " tabular-nums" : "";
  if (error) return <span id={id} className={`${helpClass}${digits} font-medium text-bad`}>{error}</span>;
  if (help) return <span id={id} className={`${helpClass}${digits} text-muted`}>{help}</span>;
  return null;
}

type FieldProps = {
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string;
  help?: string;
  placeholder?: string;
  prefix?: string;
  type?: "text" | "tel" | "email" | "password";
  autoComplete?: string;
  invalid?: boolean;
  inputMode?: "decimal";
};

// invalid marks the box red without replacing the help text, like a wrong password.
export function Field({ label, value, onChange, error, help, placeholder, prefix, type = "text", autoComplete, invalid, inputMode }: FieldProps) {
  const id = useId();
  const box = error || invalid ? "border-bad" : "border-line focus-within:border-ink";
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-[15px] font-medium">{label}</label>
      <div className={`flex min-h-14 items-center gap-2.5 rounded-card border-2 bg-surface px-4 py-3.5 ${box}`}>
        {prefix && <span className="border-r border-line pr-2.5 text-[17px] font-semibold text-muted">{prefix}</span>}
        <input
          id={id}
          type={type}
          inputMode={inputMode ?? (type === "tel" ? "tel" : undefined)}
          autoComplete={autoComplete}
          value={value}
          placeholder={placeholder}
          onChange={(e) => onChange(e.target.value)}
          aria-invalid={error || invalid ? true : undefined}
          aria-describedby={error || help ? `${id}-help` : undefined}
          className="min-w-0 flex-1 bg-transparent text-[17px] font-semibold outline-none placeholder:font-normal placeholder:text-muted"
        />
      </div>
      <Help id={`${id}-help`} error={error} help={help} />
    </div>
  );
}

// PinField is one real password input laid over six drawn boxes, so keyboards, paste and screen readers just work.
export function PinField({ label, value, onChange, error, help, autoComplete, invalid, digitsInHelp }: Omit<FieldProps, "placeholder" | "prefix" | "type"> & { digitsInHelp?: boolean }) {
  const id = useId();
  const [focused, setFocused] = useState(false);
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-[15px] font-medium">{label}</label>
      <div className="relative flex gap-2">
        {Array.from({ length: 6 }, (_, i) => {
          const next = focused && i === Math.min(value.length, 5);
          const border = error || invalid ? "border-bad" : next ? "border-ink" : "border-line";
          return (
            <span key={i} aria-hidden="true" className={`flex h-14 w-12 items-center justify-center rounded-[14px] border-2 bg-surface text-xl font-bold ${border}`}>
              {i < value.length ? "●" : ""}
            </span>
          );
        })}
        <input
          id={id}
          type="password"
          inputMode="numeric"
          autoComplete={autoComplete}
          maxLength={6}
          value={value}
          onChange={(e) => onChange(onlyDigits(e.target.value))}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          aria-invalid={error || invalid ? true : undefined}
          aria-describedby={error || help ? `${id}-help` : undefined}
          className="absolute inset-0 cursor-text opacity-0"
        />
      </div>
      <Help id={`${id}-help`} error={error} help={help} numeric={digitsInHelp} />
    </div>
  );
}

// PinPad is a PIN screen like a phone's: the title and six dots in the middle, and the phone's own
// number keyboard. The parent sends the PIN when the sixth digit arrives, so there is no button.
// After an error the parent clears the value and the six dots stay red until the next digit.
export function PinPad({ title, value, onChange, error, busy, autoComplete }: { title: string; value: string; onChange: (v: string) => void; error?: string; busy?: string; autoComplete: string }) {
  const id = useId();
  const dot = error && value.length === 0 ? "bg-bad" : "";
  return (
    <div className="flex flex-col items-center px-6 pt-36 pb-10 text-center">
      <h2 className="text-[26px] leading-tight font-bold">
        <label htmlFor={id}>{title}</label>
      </h2>
      <div className="relative mt-1 flex gap-5 px-4 py-4">
        {Array.from({ length: 6 }, (_, i) => (
          <span key={i} aria-hidden="true" className={`size-3.5 rounded-full ${dot || (i < value.length ? "bg-ink" : "border-2 border-line")}`} />
        ))}
        <input
          id={id}
          type="password"
          inputMode="numeric"
          autoComplete={autoComplete}
          autoFocus
          maxLength={6}
          value={value}
          readOnly={!!busy}
          onChange={(e) => onChange(onlyDigits(e.target.value))}
          aria-invalid={error ? true : undefined}
          aria-describedby={`${id}-msg`}
          className="absolute inset-0 cursor-pointer opacity-0"
        />
      </div>
      <p id={`${id}-msg`} aria-live="polite" className={`mt-1 flex min-h-5 items-center gap-2 text-sm leading-5 font-medium ${error ? "text-bad" : "text-muted"}`}>
        {error ? error : busy ? <><Spinner />{busy}</> : null}
      </p>
    </div>
  );
}

// Spinner turns while something is being sent; it takes the colour of the text next to it.
export function Spinner() {
  return <span aria-hidden="true" className="inline-block size-[18px] shrink-0 animate-spin rounded-full border-2 border-current border-t-transparent" />;
}

// fit sizes the button to its text instead of the full width, for wide back office screens.
// busy shows the spinner while a request runs; off is a button that cannot be pressed now, like after too many tries.
export function PrimaryButton({ children, busy, off, type = "submit", onClick, fit }: { children: ReactNode; busy?: boolean; off?: boolean; type?: "submit" | "button"; onClick?: () => void; fit?: boolean }) {
  const look = off ? "bg-panel text-muted disabled:cursor-not-allowed" : "bg-primary text-on-primary disabled:cursor-wait disabled:bg-muted";
  return (
    <button
      type={type}
      onClick={onClick}
      disabled={busy || off}
      aria-busy={busy || undefined}
      className={`inline-flex h-14 ${fit ? "w-fit px-12" : "w-full px-6"} cursor-pointer items-center justify-center gap-2.5 rounded-full text-base font-bold ${look} ${focusRing}`}
    >
      {busy && <Spinner />}
      {children}
    </button>
  );
}

export function SecondaryButton({ children, onClick, busy }: { children: ReactNode; onClick: () => void; busy?: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={busy}
      className={`h-14 w-full cursor-pointer rounded-full border-[1.5px] border-on-brand px-6 text-base font-bold text-on-brand disabled:cursor-wait ${focusRing}`}
    >
      {children}
    </button>
  );
}

export function SwitchLink({ question, label, href, go }: { question: string; label: string; href: string; go: (path: string) => void }) {
  return (
    <p className="text-center text-[15px] font-medium text-muted">
      {question}{" "}
      <a
        href={href}
        onClick={(e) => {
          e.preventDefault();
          go(href);
        }}
        className={`font-bold text-ink underline underline-offset-2 ${focusRing}`}
      >
        {/* The link names the action, read alone it is still clear. */}
        {label}
      </a>
    </p>
  );
}

// TextButton is a quiet action under the main ones, like signing out or going back.
export function TextButton({ children, onClick, busy }: { children: ReactNode; onClick: () => void; busy?: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={busy}
      className={`mx-auto min-h-11 cursor-pointer px-4 text-[15px] font-bold text-ink underline underline-offset-2 disabled:cursor-wait disabled:text-muted ${focusRing}`}
    >
      {children}
    </button>
  );
}

// ListRow is one line in a list: a round badge, a title, and a detail under it.
// With onClick it is a button and shows the › arrow, unless add marks the yellow "+" row on top of a list.
export function ListRow({ badge, title, detail, onClick, add }: { badge: string; title: string; detail?: string; onClick?: () => void; add?: boolean }) {
  const inner = (
    <>
      <span aria-hidden="true" className={`flex size-11 shrink-0 items-center justify-center rounded-full font-bold ${add ? "bg-brand text-[22px] text-on-brand" : "bg-panel text-[15px]"}`}>{badge}</span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="text-base font-bold break-words">{title}</span>
        {detail && <span className="text-sm break-words text-muted">{detail}</span>}
      </span>
      {onClick && !add && <span aria-hidden="true" className="text-[26px] font-medium text-muted">›</span>}
    </>
  );
  const row = "flex min-h-[70px] w-full items-center gap-3.5 py-3 text-left";
  if (!onClick) return <div className={row}>{inner}</div>;
  return (
    <button type="button" onClick={onClick} className={`${row} cursor-pointer rounded-card ${focusRing}`}>
      {inner}
    </button>
  );
}
