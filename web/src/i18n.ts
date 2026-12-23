export type Lang = "id" | "en";

export const LANGS: readonly Lang[] = ["id", "en"];

// Key in localStorage. Written only when the user presses a language button.
export const LANG_STORAGE_KEY = "ezmonin.lang";
// The back office keeps its own choice, so Siti picking ID never changes what an Operator sees.
export const OFFICE_LANG_STORAGE_KEY = "ezmonin.lang.backoffice";

const id = {
  chooseLanguage: "Pilih bahasa",
  checking: "memeriksa",
  ok: "ok",
  databaseUnreachable: "database tidak bisa dihubungi",
  apiUnreachable: "API tidak bisa dihubungi",

  signupTitle: "Buat akun baru",
  loginTitle: "Masuk dengan nomor HP",
  nameLabel: "Nama lengkap",
  namePlaceholder: "Nama sesuai paspor",
  phoneLabel: "Nomor HP Malaysia",
  phoneHelp: "Satu nomor untuk satu akun",
  pinNewLabel: "PIN 6 angka",
  pinNewHelp: "Bukan 6 angka sama atau berurutan, seperti 111111 atau 123456",
  pinAgainLabel: "Ulangi PIN",
  pinLabel: "PIN",
  pinLoginHelp: "Setelah 5 kali salah, akun dikunci 15 menit",
  signupButton: "Buat akun",
  signupBusy: "Membuat akun…",
  loginButton: "Masuk ke akun",
  loginBusy: "Memeriksa PIN…",
  haveAccount: "Sudah punya akun?",
  noAccount: "Belum punya akun?",

  invalid_name: "Nama 2 sampai 60 huruf, tanpa angka",
  invalid_phone: "Nomor HP Malaysia diawali 01, 10 atau 11 angka",
  invalid_pin: "PIN harus 6 angka",
  weak_pin: "PIN terlalu mudah ditebak, seperti 123456 atau 111111",
  pin_mismatch: "PIN kedua tidak sama dengan PIN pertama",
  phoneTakenTitle: "Nomor ini sudah punya akun EZMonin",
  phoneTakenBody: "Akun baru tidak dibuat. Masuk dengan nomor ini, atau pakai nomor lain.",
  wrongTitle: "Nomor HP atau PIN salah",
  wrongBody: "Ketik ulang PIN. Setelah 5 kali salah, akun dikunci 15 menit.",
  lockedTitle: "Akun dikunci sampai {time}",
  lockedBody: "PIN salah 5 kali. Data akun tidak berubah. Setelah {time}, coba masuk lagi.",
  offlineTitle: "EZMonin tidak bisa dihubungi",
  signupOfflineBody: "Akun belum dibuat. Periksa internet, lalu tekan Buat akun lagi.",
  loginOfflineBody: "Kamu belum masuk. Periksa internet, lalu tekan Masuk ke akun lagi.",

  hello: "Halo,",
  walletBalance: "Saldo dompet",
  logoutButton: "Keluar dari akun",
  homeErrorTitle: "Data akun gagal dimuat",
  homeErrorBody: "Kamu masih masuk. Tidak ada yang berubah.",
  homeReload: "Muat ulang beranda",
  loading: "Memuat",

  backOffice: "Back office",
  officeSignInTitle: "Masuk sebagai Operator",
  emailLabel: "Email",
  passwordLabel: "Password",
  passwordPlaceholder: "Minimal 12 karakter",
  passwordHelp: "Setelah 5 kali salah, akun dikunci 15 menit",
  officeSignInButton: "Masuk",
  officeSignInBusy: "Memeriksa…",
  officeNoSignup: "Akun Operator dibuat oleh administrator. Tidak ada pendaftaran.",
  officeWrongTitle: "Email atau password salah",
  officeWrongBody: "Ketik ulang password. Setelah 5 kali salah, akun dikunci 15 menit.",
  officeLockedBody: "Password salah 5 kali. Data akun tidak berubah. Setelah {time}, coba masuk lagi.",
  officeOfflineBody: "Kamu belum masuk. Periksa internet, lalu tekan Masuk lagi.",
  officeSignedIn: "Sudah masuk sebagai Operator",
  officeEmpty: "Belum ada halaman back office.",
  officeSignOut: "Keluar",
  officeReload: "Muat ulang back office",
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

    signupTitle: "Create a new account",
    loginTitle: "Sign in with your phone number",
    nameLabel: "Full name",
    namePlaceholder: "Name as in your passport",
    phoneLabel: "Malaysian phone number",
    phoneHelp: "One number for one account",
    pinNewLabel: "6-digit PIN",
    pinNewHelp: "Not 6 equal or consecutive digits, like 111111 or 123456",
    pinAgainLabel: "Repeat PIN",
    pinLabel: "PIN",
    pinLoginHelp: "After 5 wrong tries the account locks for 15 minutes",
    signupButton: "Create account",
    signupBusy: "Creating account…",
    loginButton: "Sign in",
    loginBusy: "Checking PIN…",
    haveAccount: "Already have an account?",
    noAccount: "No account yet?",

    invalid_name: "Name must be 2 to 60 letters, no digits",
    invalid_phone: "Malaysian numbers start with 01 and have 10 or 11 digits",
    invalid_pin: "PIN must be 6 digits",
    weak_pin: "PIN is too easy to guess, like 123456 or 111111",
    pin_mismatch: "The second PIN does not match the first",
    phoneTakenTitle: "This number already has an EZMonin account",
    phoneTakenBody: "No new account was created. Sign in with this number, or use another one.",
    wrongTitle: "Phone number or PIN is wrong",
    wrongBody: "Type the PIN again. After 5 wrong tries the account locks for 15 minutes.",
    lockedTitle: "Account locked until {time}",
    lockedBody: "Wrong PIN 5 times. Nothing in the account changed. After {time}, try again.",
    offlineTitle: "Cannot reach EZMonin",
    signupOfflineBody: "No account was created. Check your internet, then press Create account again.",
    loginOfflineBody: "You are not signed in. Check your internet, then press Sign in again.",

    hello: "Hello,",
    walletBalance: "Wallet balance",
    logoutButton: "Sign out",
    homeErrorTitle: "Account details failed to load",
    homeErrorBody: "You are still signed in. Nothing changed.",
    homeReload: "Reload home",
    loading: "Loading",

    backOffice: "Back office",
    officeSignInTitle: "Sign in as Operator",
    emailLabel: "Email",
    passwordLabel: "Password",
    passwordPlaceholder: "At least 12 characters",
    passwordHelp: "After 5 wrong tries the account is locked for 15 minutes",
    officeSignInButton: "Sign in",
    officeSignInBusy: "Checking…",
    officeNoSignup: "Operator accounts are created by an administrator. There is no sign-up.",
    officeWrongTitle: "Email or password is wrong",
    officeWrongBody: "Type the password again. After 5 wrong tries the account is locked for 15 minutes.",
    officeLockedBody: "5 wrong passwords. Nothing in the account changed. Try again after {time}.",
    officeOfflineBody: "You are not signed in. Check your internet, then press Sign in again.",
    officeSignedIn: "Signed in as Operator",
    officeEmpty: "No back office pages yet.",
    officeSignOut: "Sign out",
    officeReload: "Reload back office",
  },
};

// initialLang uses the stored choice, else the fallback: "id" for Pengirim screens, "en" for the back office.
export function initialLang(stored: string | null, fallback: Lang = "id"): Lang {
  return stored === "id" || stored === "en" ? stored : fallback;
}

// fill replaces {name} placeholders in a message.
export function fill(text: string, values: Record<string, string>): string {
  return text.replace(/\{(\w+)\}/g, (all, key: string) => values[key] ?? all);
}
