export type Lang = "id" | "en";

export const LANGS: readonly Lang[] = ["id", "en"];

// Key in localStorage. Written only when the user presses a language button.
export const LANG_STORAGE_KEY = "ezmonin.lang";

const id = {
  chooseLanguage: "Pilih bahasa",
  checking: "memeriksa",
  ok: "ok",
  databaseUnreachable: "database tidak bisa dihubungi",
  apiUnreachable: "API tidak bisa dihubungi",
};

export type MessageKey = keyof typeof id;

// The type makes every key required in both languages, so a missing word fails the build.
export const messages: Record<Lang, Record<MessageKey, string>> = {
  id,
  en: {
    chooseLanguage: "Choose language",
    checking: "checking",
    ok: "ok",
    databaseUnreachable: "database unreachable",
    apiUnreachable: "api unreachable",
  },
};

// limit: one default for every screen; Operator screens need "en" as their default when they exist.
export function initialLang(stored: string | null): Lang {
  return stored === "id" || stored === "en" ? stored : "id";
}
