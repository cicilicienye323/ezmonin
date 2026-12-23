// Two back office charts drawn as SVG: one series each, so no legend; values are also in a table.
import { useContext, useState, type ReactNode } from "react";
import type { RateHour, VolumeDay } from "./api";
import { formatMYR, formatRate } from "./money";
import { niceTicks } from "./office";
import { LangContext, useT } from "./ui";

const W = 640;
const H = 220;
const pad = { top: 12, right: 12, bottom: 28, left: 72 };
const plotW = W - pad.left - pad.right;
const plotH = H - pad.top - pad.bottom;
// Slot 1 of the validated default chart palette; text keeps the text inks.
const series = "#257de0";

const hourMs = 3600_000;

function ChartFrame({ title, note, empty, children, table }: { title: string; note?: string; empty: boolean; children: ReactNode; table: ReactNode }) {
  const t = useT();
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2 rounded-card border-2 border-line p-4">
      <h3 className="text-[17px] font-bold">{title}</h3>
      {note && <p className="text-sm text-muted">{note}</p>}
      {empty ? <p className="py-16 text-center text-base text-muted">{t("chartEmpty")}</p> : children}
      {!empty && (
        <details className="text-sm">
          <summary className="cursor-pointer py-2 font-semibold">{t("showTable")}</summary>
          <div className="overflow-x-auto">{table}</div>
        </details>
      )}
    </section>
  );
}

function YAxis({ ticks, y, format }: { ticks: number[]; y: (v: number) => number; format: (v: number) => string }) {
  return (
    <g>
      {ticks.map((v) => (
        <g key={v}>
          <line x1={pad.left} x2={W - pad.right} y1={y(v)} y2={y(v)} stroke="#8a877c" strokeOpacity={0.3} />
          <text x={pad.left - 8} y={y(v)} dy="0.32em" textAnchor="end" fontSize={12} fill="#5c5a52">
            {format(v)}
          </text>
        </g>
      ))}
    </g>
  );
}

function Tooltip({ x, lines }: { x: number; lines: [string, string][] }) {
  // x is a share of the chart width; the box flips to the left past the middle.
  const left = x < 0.5;
  return (
    <div
      role="presentation"
      className="pointer-events-none absolute top-2 rounded-xl border border-line bg-surface px-3 py-2 text-sm shadow-sm"
      style={left ? { left: `calc(${x * 100}% + 12px)` } : { right: `calc(${(1 - x) * 100}% + 12px)` }}
    >
      {lines.map(([label, value]) => (
        <div key={label} className="flex justify-between gap-4 whitespace-nowrap">
          <span className="text-muted">{label}</span>
          <strong className="tabular-nums">{value}</strong>
        </div>
      ))}
    </div>
  );
}

function hourLabel(iso: string, lang: string) {
  return new Intl.DateTimeFormat(lang === "id" ? "id-ID" : "en-MY", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(iso));
}

function dayLabel(day: string, lang: string) {
  return new Intl.DateTimeFormat(lang === "id" ? "id-ID" : "en-MY", { day: "numeric", month: "short", timeZone: "UTC" }).format(new Date(`${day}T00:00:00Z`));
}

const thClass = "px-2 py-1.5 text-left font-semibold";
const tdClass = "px-2 py-1.5 tabular-nums";

// RateChart shows the last partner rate of each hour as a line over its lowest-to-highest band.
export function RateChart({ hours }: { hours: RateHour[] }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [hover, setHover] = useState<number | null>(null);
  const end = hours.length ? Date.parse(hours[hours.length - 1].hour) : 0;
  const slots = 24;
  const start = end - (slots - 1) * hourMs;
  const ticks = niceTicks(Math.min(...hours.map((h) => h.low)), Math.max(...hours.map((h) => h.high)));
  const lo = ticks[0];
  const hi = ticks[ticks.length - 1];
  const x = (iso: string) => pad.left + ((Date.parse(iso) - start) / hourMs + 0.5) * (plotW / slots);
  const y = (v: number) => pad.top + plotH - ((v - lo) / (hi - lo)) * plotH;

  // A gap of more than one hour breaks the line, so a missing hour is not drawn as data.
  const runs: RateHour[][] = [];
  hours.forEach((h, i) => {
    if (i === 0 || Date.parse(h.hour) - Date.parse(hours[i - 1].hour) > hourMs) runs.push([]);
    runs[runs.length - 1].push(h);
  });
  const shown = hover === null ? null : hours[hover];

  return (
    <ChartFrame
      title={t("rateChartTitle")}
      note={t("rateChartNote")}
      empty={hours.length === 0}
      table={
        <table className="w-full">
          <thead>
            <tr>
              {(["colHour", "colLow", "colHigh", "colLast", "colCustomer"] as const).map((k) => <th key={k} className={thClass}>{t(k)}</th>)}
            </tr>
          </thead>
          <tbody>
            {hours.map((h) => (
              <tr key={h.hour} className="border-t border-line/40">
                <td className={tdClass}>{hourLabel(h.hour, lang)}</td>
                <td className={tdClass}>{formatRate(h.low)}</td>
                <td className={tdClass}>{formatRate(h.high)}</td>
                <td className={tdClass}>{formatRate(h.last)}</td>
                <td className={tdClass}>{formatRate(h.customer_last)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }
    >
      <div className="relative">
        <svg viewBox={`0 0 ${W} ${H}`} className="block h-auto w-full" role="img" aria-label={t("rateChartTitle")} onPointerLeave={() => setHover(null)}>
          <YAxis ticks={ticks} y={y} format={formatRate} />
          {runs.map((run) => (
            <g key={run[0].hour}>
              <path
                d={`M${run.map((h) => `${x(h.hour)},${y(h.high)}`).join("L")}L${[...run].reverse().map((h) => `${x(h.hour)},${y(h.low)}`).join("L")}Z`}
                fill={series}
                fillOpacity={0.15}
                stroke={run.length === 1 ? series : "none"}
                strokeOpacity={0.4}
              />
              <path d={`M${run.map((h) => `${x(h.hour)},${y(h.last)}`).join("L")}`} fill="none" stroke={series} strokeWidth={2} strokeLinejoin="round" />
            </g>
          ))}
          {hours.map((h, i) => (
            <g key={h.hour}>
              {(i === hover || hours.length <= 3) && <circle cx={x(h.hour)} cy={y(h.last)} r={4} fill={series} stroke="#ffffff" strokeWidth={2} />}
              <rect
                x={x(h.hour) - plotW / slots / 2}
                y={pad.top}
                width={plotW / slots}
                height={plotH}
                fill="transparent"
                tabIndex={0}
                aria-label={`${hourLabel(h.hour, lang)} ${formatRate(h.last)}`}
                onPointerEnter={() => setHover(i)}
                onFocus={() => setHover(i)}
                onBlur={() => setHover(null)}
              />
            </g>
          ))}
          {Array.from({ length: slots }, (_, i) => i)
            .filter((i) => (slots - 1 - i) % 6 === 0)
            .map((i) => {
              const iso = new Date(start + i * hourMs).toISOString();
              return (
                <text key={i} x={x(iso)} y={H - 8} textAnchor="middle" fontSize={12} fill="#5c5a52">
                  {hourLabel(iso, lang)}
                </text>
              );
            })}
        </svg>
        {shown && (
          <Tooltip
            x={(x(shown.hour) / W)}
            lines={[
              [t("colHour"), hourLabel(shown.hour, lang)],
              [t("colLast"), formatRate(shown.last)],
              [t("colLow"), formatRate(shown.low)],
              [t("colHigh"), formatRate(shown.high)],
              [t("colCustomer"), formatRate(shown.customer_last)],
            ]}
          />
        )}
      </div>
    </ChartFrame>
  );
}

function axisRM(sen: number) {
  return `RM${Math.round(sen / 100).toLocaleString("en-MY")}`;
}

// VolumeChart shows the Ringgit of received transfers per Malaysian day.
export function VolumeChart({ days }: { days: VolumeDay[] }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [hover, setHover] = useState<number | null>(null);
  const ticks = niceTicks(0, Math.max(...days.map((d) => d.paid_amount), 0));
  const hi = ticks[ticks.length - 1];
  const slot = plotW / Math.max(days.length, 1);
  const barW = Math.min(slot - 2, 28); // the 2px surface gap between bars
  const y = (v: number) => pad.top + plotH - (v / hi) * plotH;
  const shown = hover === null ? null : days[hover];
  const nothing = days.every((d) => d.paid_count === 0 && d.failed_count === 0 && d.open_count === 0);

  return (
    <ChartFrame
      title={t("volumeChartTitle")}
      empty={nothing}
      table={
        <table className="w-full">
          <thead>
            <tr>
              {(["colDay", "colPaid", "colAmount", "colFailed", "colOpen"] as const).map((k) => <th key={k} className={thClass}>{t(k)}</th>)}
            </tr>
          </thead>
          <tbody>
            {days.map((d) => (
              <tr key={d.day} className="border-t border-line/40">
                <td className={tdClass}>{dayLabel(d.day, lang)}</td>
                <td className={tdClass}>{d.paid_count}</td>
                <td className={tdClass}>{formatMYR(d.paid_amount)}</td>
                <td className={tdClass}>{d.failed_count}</td>
                <td className={tdClass}>{d.open_count}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }
    >
      <div className="relative">
        <svg viewBox={`0 0 ${W} ${H}`} className="block h-auto w-full" role="img" aria-label={t("volumeChartTitle")} onPointerLeave={() => setHover(null)}>
          <YAxis ticks={ticks} y={y} format={axisRM} />
          {days.map((d, i) => {
            const cx = pad.left + (i + 0.5) * slot;
            const top = y(d.paid_amount);
            const base = y(0);
            const r = Math.min(4, (base - top) / 2, barW / 2);
            return (
              <g key={d.day}>
                {d.paid_amount > 0 && (
                  <path
                    d={`M${cx - barW / 2},${base}V${top + r}Q${cx - barW / 2},${top} ${cx - barW / 2 + r},${top}H${cx + barW / 2 - r}Q${cx + barW / 2},${top} ${cx + barW / 2},${top + r}V${base}Z`}
                    fill={series}
                    fillOpacity={hover === null || hover === i ? 1 : 0.6}
                  />
                )}
                {i % 2 === (days.length - 1) % 2 && (
                  <text x={cx} y={H - 8} textAnchor="middle" fontSize={12} fill="#5c5a52">
                    {dayLabel(d.day, lang)}
                  </text>
                )}
                <rect
                  x={cx - slot / 2}
                  y={pad.top}
                  width={slot}
                  height={plotH}
                  fill="transparent"
                  tabIndex={0}
                  aria-label={`${dayLabel(d.day, lang)} ${formatMYR(d.paid_amount)}`}
                  onPointerEnter={() => setHover(i)}
                  onFocus={() => setHover(i)}
                  onBlur={() => setHover(null)}
                />
              </g>
            );
          })}
          <line x1={pad.left} x2={W - pad.right} y1={y(0)} y2={y(0)} stroke="#5c5a52" />
        </svg>
        {shown && (
          <Tooltip
            x={(pad.left + (hover! + 0.5) * slot) / W}
            lines={[
              [t("colDay"), dayLabel(shown.day, lang)],
              [t("colAmount"), formatMYR(shown.paid_amount)],
              [t("colPaid"), String(shown.paid_count)],
              [t("colFailed"), String(shown.failed_count)],
              [t("colOpen"), String(shown.open_count)],
            ]}
          />
        )}
      </div>
    </ChartFrame>
  );
}
