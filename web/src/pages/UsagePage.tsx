/**
 * Usage page: "mission control" token analytics + per-request terminal log.
 */

import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useHeaderRefresh } from '@/hooks/useHeaderRefresh';
import { useAuthStore, useUsagePrefsStore } from '@/stores';
import { estimateRequestCost, formatUsd } from '@/utils/modelPricing';
import { formatUpstreamCredential } from '@/utils/usageCredential';
import {
  usageApi,
  type UsageGroupStat,
  type UsagePoint,
  type UsageRange,
  type UsageRecord,
  type UsageStatsResponse,
} from '@/services/api';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { LoadingSpinner } from '@/components/ui/LoadingSpinner';
import { EmptyState } from '@/components/ui/EmptyState';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import {
  IconAlertTriangle,
  IconRefreshCw,
  IconSearch,
  IconChevronLeft,
  IconChevronRight,
} from '@/components/ui/icons';
import styles from './UsagePage.module.scss';

const RANGES: UsageRange[] = ['1h', '6h', '24h', '7d', '30d', 'all'];
const PAGE_SIZE = 50;
const LIVE_TAIL_INTERVAL_MS = 3000;

type T = (key: string) => string;

/* ---------------- formatting helpers ---------------- */

function formatNumber(n: number): string {
  if (!Number.isFinite(n)) return '0';
  if (Math.abs(n) >= 1_000_000_000) return (n / 1_000_000_000).toFixed(2) + 'B';
  if (Math.abs(n) >= 1_000_000) return (n / 1_000_000).toFixed(2) + 'M';
  if (Math.abs(n) >= 1_000) return (n / 1_000).toFixed(2) + 'K';
  return Math.round(n).toLocaleString();
}

function formatMs(ms: number): string {
  if (!ms) return '0ms';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(2)}s`;
}

function formatTPS(tps: number | null | undefined): string {
  return tps != null && Number.isFinite(tps) && tps >= 0 ? `${tps.toFixed(1)}` : '—';
}

function formatPct(v: number, digits = 1): string {
  return Number.isFinite(v) ? `${v.toFixed(digits)}%` : '—';
}

function formatTs(iso: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
}

function formatShortTs(iso: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function bucketLabel(iso: string, bucketSeconds: number): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  if (bucketSeconds >= 86400) return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
}

/** True when the backend returned a zero-value (unbounded) timestamp. */
function isZeroTs(iso: string): boolean {
  if (!iso) return true;
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) || d.getFullYear() < 1970;
}

function latencyTone(ms: number): 'fast' | 'mid' | 'slow' {
  if (ms < 2000) return 'fast';
  if (ms < 8000) return 'mid';
  return 'slow';
}

function maskKey(key: string): string {
  if (!key) return '(none)';
  if (key.length <= 8) return key;
  return `${key.slice(0, 4)}…${key.slice(-4)}`;
}

function quantile(sorted: number[], q: number): number {
  if (!sorted.length) return 0;
  const pos = (sorted.length - 1) * q;
  const lo = Math.floor(pos);
  const hi = Math.ceil(pos);
  return sorted[lo] + (sorted[hi] - sorted[lo]) * (pos - lo);
}

function recordCost(r: UsageRecord): number {
  return estimateRequestCost(r.Model, r.InputTokens, r.OutputTokens, r.ReasoningTokens).cost;
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

const easeOutCubic = (x: number): number => 1 - Math.pow(1 - x, 3);

/** Count the hero number towards its target (instant under reduced motion). */
function useCountUp(target: number, format: (n: number) => string): string {
  const [display, setDisplay] = useState(() => format(0));
  const currentRef = useRef(0);

  useEffect(() => {
    if (prefersReducedMotion() || !Number.isFinite(target)) {
      currentRef.current = target;
      setDisplay(format(target));
      return;
    }
    const from = currentRef.current;
    if (from === target) {
      setDisplay(format(target));
      return;
    }
    let raf = 0;
    const duration = 700;
    const start = performance.now();
    const tick = (now: number) => {
      const p = Math.min(1, (now - start) / duration);
      const value = from + (target - from) * easeOutCubic(p);
      currentRef.current = value;
      setDisplay(format(value));
      if (p < 1) {
        raf = requestAnimationFrame(tick);
      } else {
        currentRef.current = target;
        setDisplay(format(target));
      }
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target]);

  return display;
}

/* ---------------- shell ---------------- */

interface PanelProps {
  label: ReactNode;
  extra?: ReactNode;
  span?: 4 | 6 | 8 | 12;
  className?: string;
  children: ReactNode;
}

function Panel({ label, extra, span, className, children }: PanelProps) {
  return (
    <section className={`${styles.panel} ${span ? styles[`span${span}`] : ''} ${className ?? ''}`}>
      <header className={styles.panelHeader}>
        <span className={styles.microLabel}>{label}</span>
        {extra && <div className={styles.panelExtra}>{extra}</div>}
      </header>
      <div className={styles.panelBody}>{children}</div>
    </section>
  );
}

function Empty({ t, records = false }: { t: T; records?: boolean }) {
  return <EmptyState title={t(records ? 'usage.no_records' : 'usage.no_data')} />;
}

/* ---------------- hero ---------------- */

function Sparkline({ values }: { values: number[] }) {
  if (values.length < 2) return null;
  const max = Math.max(1, ...values);
  const pts = values.map((v, i) => `${((i / (values.length - 1)) * 100).toFixed(2)},${(30 - (v / max) * 28).toFixed(2)}`);
  return (
    <svg className={styles.sparkline} viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden="true">
      <path d={`M0,30 L${pts.join(' L')} L100,30 Z`} className={styles.sparkArea} />
      <path d={`M${pts.join(' L')}`} className={styles.sparkLine} />
    </svg>
  );
}

function SegmentedBar({ rate }: { rate: number }) {
  const filled = Math.round(Math.max(0, Math.min(100, rate)) / 5);
  const tone = rate >= 99 ? styles.segOk : rate >= 95 ? styles.segAccent : rate >= 90 ? styles.segWarn : styles.segErr;
  return (
    <span className={styles.segBar} aria-label={formatPct(rate)}>
      {Array.from({ length: 20 }).map((_, i) => (
        <span key={i} className={`${styles.seg} ${i < filled ? tone : ''}`} />
      ))}
    </span>
  );
}

interface HeroProps {
  stats: UsageStatsResponse;
  successRate: number;
  pageCost: number;
  recordCount: number;
  t: T;
}

function Hero({ stats, successRate, pageCost, recordCount, t }: HeroProps) {
  const s = stats.summary;
  const hero = useCountUp(s.total_tokens, formatNumber);
  return (
    <section className={`${styles.hero} ${styles.span12}`}>
      <div className={styles.heroMain}>
        <span className={styles.microLabel}>{t('usage.hero_label')}</span>
        <div className={styles.heroNumber}>{hero}</div>
        <div className={styles.heroSplit}>
          <span className={styles.tokIn}>in {formatNumber(s.total_input_tokens)}</span>
          <span className={styles.tokOut}>out {formatNumber(s.total_output_tokens)}</span>
        </div>
        <Sparkline values={(stats.series || []).map((p) => p.total_tokens)} />
      </div>
      <div className={styles.kpis}>
        <div className={styles.kpi}>
          <span className={styles.microLabel}>{t('usage.stat_total_requests')}</span>
          <span className={styles.kpiValue}>{formatNumber(s.total_requests)}</span>
          <span className={styles.kpiSub}>
            {formatNumber(s.succeeded_requests)} {t('usage.stat_ok')}
          </span>
        </div>
        <div className={styles.kpi}>
          <span className={styles.microLabel}>{t('usage.stat_success_rate')}</span>
          <span className={styles.kpiValue}>{successRate >= 0 ? formatPct(successRate) : '—'}</span>
          {successRate >= 0 && <SegmentedBar rate={successRate} />}
          <span className={`${styles.kpiSub} ${s.failed_requests > 0 ? styles.textErr : ''}`}>
            {formatNumber(s.failed_requests)} {t('usage.col_failed')}
          </span>
        </div>
        <div className={styles.kpi}>
          <span className={styles.microLabel}>{t('usage.stat_avg_latency')}</span>
          <span className={styles.kpiValue}>{formatMs(s.avg_latency_ms)}</span>
          <span className={styles.kpiSub}>
            {t('usage.kpi_ttft')} {formatMs(s.avg_ttft_ms)}
          </span>
        </div>
        <div className={styles.kpi} title={t('usage.tps_avg_hint')}>
          <span className={styles.microLabel}>{t('usage.stat_avg_tps')}</span>
          <span className={styles.kpiValue}>{formatTPS(s.avg_tps)}</span>
          <span className={styles.kpiSub}>tok/s</span>
        </div>
        <div className={styles.kpi} title={t('usage.kpi_cost_hint')}>
          <span className={styles.microLabel}>{t('usage.kpi_cost')}</span>
          <span className={styles.kpiValue}>{formatUsd(pageCost)}</span>
          <span className={styles.kpiSub}>n={recordCount}</span>
        </div>
      </div>
      <div className={styles.ticker}>
        <span>
          <b>{t('usage.stat_cached')}</b> {formatNumber(s.total_cached_tokens)}
        </span>
        <span>
          <b>{t('usage.stat_reasoning')}</b> {formatNumber(s.total_reasoning_tokens)}
        </span>
        <span>
          <b>{t('usage.stat_models')}</b> {s.unique_models}
        </span>
        <span>
          <b>{t('usage.stat_api_keys')}</b> {s.unique_api_keys}
        </span>
        <span>
          <b>{t('usage.stat_auths')}</b> {s.unique_auth_files}
        </span>
        <span className={styles.tickerWindow}>
          {isZeroTs(s.from) || isZeroTs(s.to)
            ? t('usage.range_all')
            : `${formatShortTs(s.from)} → ${formatShortTs(s.to)}`}
        </span>
      </div>
    </section>
  );
}

/* ---------------- main chart ---------------- */

function MainChart({ points, bucketSeconds, t }: { points: UsagePoint[]; bucketSeconds: number; t: T }) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  if (!points.length) return null;

  const W = 900;
  const H = 280;
  const PL = 56;
  const PR = 48;
  const PT = 16;
  const PB = 28;
  const plotW = W - PL - PR;
  const plotB = H - PB;
  const n = points.length;
  const step = plotW / n;

  const maxTok = Math.max(1, ...points.map((p) => p.input_tokens + p.output_tokens));
  const maxReq = Math.max(1, ...points.map((p) => p.requests));
  const x = (i: number) => PL + (i + 0.5) * step;
  const yT = (v: number) => plotB - (v / maxTok) * (plotB - PT);
  const yR = (v: number) => plotB - (v / maxReq) * (plotB - PT);

  const band = (lower: number[], upper: number[]) => {
    const top = upper.map((v, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${yT(v).toFixed(1)}`).join(' ');
    const bottom = lower
      .map((v, i) => [x(i), yT(v)] as const)
      .reverse()
      .map(([px, py]) => `L${px.toFixed(1)},${py.toFixed(1)}`)
      .join(' ');
    return `${top} ${bottom} Z`;
  };

  const zeros = points.map(() => 0);
  const ins = points.map((p) => p.input_tokens);
  const tops = points.map((p) => p.input_tokens + p.output_tokens);
  const barW = Math.max(1, Math.min(14, step * 0.55));
  const labelEvery = Math.max(1, Math.ceil(n / 8));
  const hovered = hoverIdx !== null ? points[hoverIdx] : null;
  const hoverPct = hoverIdx !== null ? (x(hoverIdx) / W) * 100 : 0;

  return (
    <div className={styles.chartWrap} onMouseLeave={() => setHoverIdx(null)}>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        className={styles.chartSvg}
        role="img"
        aria-label={t('usage.chart_title')}
        onMouseMove={(e) => {
          const rect = e.currentTarget.getBoundingClientRect();
          const relX = ((e.clientX - rect.left) / rect.width) * W;
          const idx = Math.floor(((relX - PL) / plotW) * n);
          setHoverIdx(Math.max(0, Math.min(n - 1, idx)));
        }}
      >
        {[0, 0.25, 0.5, 0.75, 1].map((f) => {
          const y = PT + f * (plotB - PT);
          return (
            <g key={f}>
              <line x1={PL} x2={W - PR} y1={y} y2={y} className={styles.gridLine} />
              <text x={PL - 8} y={y + 4} textAnchor="end" className={styles.axisText}>
                {formatNumber(maxTok * (1 - f))}
              </text>
              <text x={W - PR + 8} y={y + 4} className={`${styles.axisText} ${styles.axisReq}`}>
                {formatNumber(Math.round(maxReq * (1 - f)))}
              </text>
            </g>
          );
        })}
        <text x={8} y={PT - 4} className={styles.axisTitle}>
          TOK
        </text>
        <text x={W - 8} y={PT - 4} textAnchor="end" className={`${styles.axisTitle} ${styles.axisReq}`}>
          REQ
        </text>
        {points.map((p, i) => (
          <rect
            key={`b${i}`}
            x={x(i) - barW / 2}
            y={yR(p.requests)}
            width={barW}
            height={Math.max(0, plotB - yR(p.requests))}
            className={styles.reqBar}
          />
        ))}
        <path d={band(zeros, ins)} className={styles.areaIn} />
        <path d={band(ins, tops)} className={styles.areaOut} />
        {points.map((p, i) =>
          i % labelEvery === 0 ? (
            <text key={`l${i}`} x={x(i)} y={H - 8} textAnchor="middle" className={styles.axisText}>
              {bucketLabel(p.bucket, bucketSeconds)}
            </text>
          ) : null
        )}
        {hoverIdx !== null && (
          <line x1={x(hoverIdx)} x2={x(hoverIdx)} y1={PT} y2={plotB} className={styles.crosshair} />
        )}
      </svg>
      {hovered && (
        <div
          className={`${styles.tooltip} ${hoverPct > 60 ? styles.tooltipFlip : ''}`}
          style={{ left: `${hoverPct}%` }}
        >
          <div className={styles.tooltipHead}>{formatTs(hovered.bucket)}</div>
          <div className={styles.tooltipRow}>
            <i className={styles.swIn} /> {t('usage.legend_input')}
            <b>{formatNumber(hovered.input_tokens)}</b>
          </div>
          <div className={styles.tooltipRow}>
            <i className={styles.swOut} /> {t('usage.legend_output')}
            <b>{formatNumber(hovered.output_tokens)}</b>
          </div>
          <div className={styles.tooltipRow}>
            <i className={styles.swReq} /> {t('usage.legend_requests')}
            <b>{hovered.requests}</b>
          </div>
          {hovered.failed > 0 && (
            <div className={`${styles.tooltipRow} ${styles.textErr}`}>
              <i className={styles.swErr} /> {t('usage.col_failed')}
              <b>{hovered.failed}</b>
            </div>
          )}
        </div>
      )}
      <div className={styles.legend}>
        <span>
          <i className={styles.swIn} /> {t('usage.legend_input')}
        </span>
        <span>
          <i className={styles.swOut} /> {t('usage.legend_output')}
        </span>
        <span>
          <i className={styles.swReq} /> {t('usage.legend_requests')}
        </span>
      </div>
    </div>
  );
}

/* ---------------- generic mini chart ---------------- */

interface MiniSeries {
  values: number[];
  kind: 'line' | 'area' | 'dots';
  cls: string;
}

interface MiniChartProps {
  series: MiniSeries[];
  yMax: number;
  yFormat: (v: number) => string;
  xLabels?: [string, string];
  refLines?: { value: number; label: string }[];
  ariaLabel: string;
}

function MiniChart({ series, yMax, yFormat, xLabels, refLines, ariaLabel }: MiniChartProps) {
  const W = 420;
  const H = 170;
  const PL = 48;
  const PR = 10;
  const PT = 10;
  const PB = xLabels ? 22 : 10;
  const plotB = H - PB;
  const max = yMax > 0 ? yMax : 1;
  const len = Math.max(...series.map((s) => s.values.length), 1);
  const x = (i: number) => PL + (len <= 1 ? 0.5 : i / (len - 1)) * (W - PL - PR);
  const y = (v: number) => plotB - (Math.min(v, max) / max) * (plotB - PT);
  const path = (vals: number[]) => vals.map((v, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(' ');

  return (
    <svg viewBox={`0 0 ${W} ${H}`} className={styles.chartSvg} role="img" aria-label={ariaLabel}>
      {[0, 0.5, 1].map((f) => {
        const yy = PT + f * (plotB - PT);
        return (
          <g key={f}>
            <line x1={PL} x2={W - PR} y1={yy} y2={yy} className={styles.gridLine} />
            <text x={PL - 6} y={yy + 4} textAnchor="end" className={styles.axisText}>
              {yFormat(max * (1 - f))}
            </text>
          </g>
        );
      })}
      {series.map((s, si) => {
        if (s.kind === 'dots') {
          return (
            <g key={si}>
              {s.values.map((v, i) => (
                <circle key={i} cx={x(i)} cy={y(v)} r={2.5} className={s.cls} />
              ))}
            </g>
          );
        }
        const d = path(s.values);
        return s.kind === 'area' ? (
          <g key={si}>
            <path d={`${d} L${x(s.values.length - 1).toFixed(1)},${plotB} L${x(0).toFixed(1)},${plotB} Z`} className={`${s.cls} ${styles.fillSoft}`} />
            <path d={d} className={`${s.cls} ${styles.stroke}`} />
          </g>
        ) : (
          <path key={si} d={d} className={`${s.cls} ${styles.stroke}`} />
        );
      })}
      {refLines?.map((r) => (
        <g key={r.label}>
          <line x1={PL} x2={W - PR} y1={y(r.value)} y2={y(r.value)} className={styles.refLine} />
          <text x={W - PR - 2} y={y(r.value) - 3} textAnchor="end" className={styles.refText}>
            {r.label} {yFormat(r.value)}
          </text>
        </g>
      ))}
      {xLabels && (
        <>
          <text x={PL} y={H - 6} className={styles.axisText}>
            {xLabels[0]}
          </text>
          <text x={W - PR} y={H - 6} textAnchor="end" className={styles.axisText}>
            {xLabels[1]}
          </text>
        </>
      )}
    </svg>
  );
}

/* ---------------- composition / heatmap / gauges ---------------- */

function CompositionBar({ summary, t }: { summary: UsageStatsResponse['summary']; t: T }) {
  const segs = [
    { label: t('usage.legend_input'), value: summary.total_input_tokens, cls: styles.swIn },
    { label: t('usage.legend_output'), value: summary.total_output_tokens, cls: styles.swOut },
    { label: t('usage.legend_reasoning'), value: summary.total_reasoning_tokens, cls: styles.swReason },
    { label: t('usage.legend_cached'), value: summary.total_cached_tokens, cls: styles.swCached },
  ];
  const sum = segs.reduce((a, s) => a + s.value, 0);
  if (sum <= 0) return <Empty t={t} />;
  return (
    <div className={styles.composition}>
      <div className={styles.compBar}>
        {segs.map((s) =>
          s.value > 0 ? (
            <span key={s.label} className={s.cls} style={{ flexGrow: s.value }} title={`${s.label} ${formatNumber(s.value)}`} />
          ) : null
        )}
      </div>
      <ul className={styles.kvList}>
        {segs.map((s) => (
          <li key={s.label}>
            <i className={s.cls} />
            <span className={styles.kvName}>{s.label}</span>
            <span>{formatNumber(s.value)}</span>
            <span className={styles.dim}>{formatPct((s.value / sum) * 100)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Heatmap({ series, t }: { series: UsagePoint[]; t: T }) {
  const reqs = series.map((p) => p.requests);
  const max = Math.max(0, ...reqs);
  const min = Math.min(...reqs);
  const level = (v: number) => (max <= 0 || v <= 0 ? 0 : Math.min(4, Math.ceil((v / max) * 4)));
  return (
    <div className={styles.heatmap}>
      <div className={styles.heatGrid}>
        {series.map((p, i) => (
          <span
            key={i}
            className={`${styles.heatCell} ${styles[`lv${level(p.requests)}`]} ${p.failed > 0 ? styles.heatFail : ''}`}
            title={`${formatTs(p.bucket)} · ${p.requests} req · ${p.failed} ${t('usage.col_failed')} · ${formatNumber(p.total_tokens)} tok`}
          />
        ))}
      </div>
      <div className={styles.heatScale}>
        <span>min {formatNumber(min)}</span>
        {[0, 1, 2, 3, 4].map((l) => (
          <span key={l} className={`${styles.heatCell} ${styles[`lv${l}`]}`} />
        ))}
        <span>max {formatNumber(max)}</span>
      </div>
    </div>
  );
}

function CacheGauge({ summary, t }: { summary: UsageStatsResponse['summary']; t: T }) {
  if (summary.total_input_tokens <= 0) return <Empty t={t} />;
  const pct = Math.min(100, (summary.total_cached_tokens / summary.total_input_tokens) * 100);
  return (
    <div className={styles.gauge}>
      <div className={styles.gaugeValue}>{formatPct(pct)}</div>
      <div className={styles.gaugeTrack}>
        <span className={styles.gaugeFill} style={{ width: `${pct}%` }} />
        {[25, 50, 75].map((m) => (
          <span key={m} className={styles.gaugeTick} style={{ left: `${m}%` }} />
        ))}
      </div>
      <div className={styles.gaugeScale}>
        <span>0</span>
        <span>50</span>
        <span>100</span>
      </div>
      <div className={styles.dim}>
        {t('usage.cache_hint')} · {formatNumber(summary.total_cached_tokens)} / {formatNumber(summary.total_input_tokens)}
      </div>
    </div>
  );
}

/* ---------------- record-derived panels ---------------- */

function LatencyScatter({ records, t }: { records: UsageRecord[]; t: T }) {
  const pts = records.filter((r) => r.LatencyMs > 0);
  if (!pts.length) return <Empty t={t} records />;
  const W = 520;
  const H = 240;
  const PL = 52;
  const PR = 12;
  const PT = 12;
  const PB = 28;
  const lat = pts.map((r) => r.LatencyMs).sort((a, b) => a - b);
  const maxLat = Math.max(1, lat[lat.length - 1]);
  const maxTok = Math.max(1, ...pts.map((r) => r.TotalTokens));
  const x = (v: number) => PL + (v / maxTok) * (W - PL - PR);
  const y = (v: number) => H - PB - (v / maxLat) * (H - PT - PB);
  const refs = [
    { label: 'p50', v: quantile(lat, 0.5) },
    { label: 'p95', v: quantile(lat, 0.95) },
  ];
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className={styles.chartSvg} role="img" aria-label={t('usage.scatter_title')}>
      {[0, 0.5, 1].map((f) => {
        const yy = PT + f * (H - PT - PB);
        return (
          <g key={f}>
            <line x1={PL} x2={W - PR} y1={yy} y2={yy} className={styles.gridLine} />
            <text x={PL - 6} y={yy + 4} textAnchor="end" className={styles.axisText}>
              {formatMs(maxLat * (1 - f))}
            </text>
          </g>
        );
      })}
      {[0, 0.5, 1].map((f) => (
        <text key={f} x={PL + f * (W - PL - PR)} y={H - 8} textAnchor={f === 0 ? 'start' : f === 1 ? 'end' : 'middle'} className={styles.axisText}>
          {formatNumber(maxTok * f)} tok
        </text>
      ))}
      {pts.map((r, i) => (
        <circle
          key={`${r.RequestID}-${i}`}
          cx={x(r.TotalTokens)}
          cy={y(r.LatencyMs)}
          r={3}
          className={r.Failed ? styles.dotErr : styles.dotAccent}
        >
          <title>{`${r.Model} · ${formatMs(r.LatencyMs)} · ${formatNumber(r.TotalTokens)} tok`}</title>
        </circle>
      ))}
      {refs.map((r) => (
        <g key={r.label}>
          <line x1={PL} x2={W - PR} y1={y(r.v)} y2={y(r.v)} className={styles.refLine} />
          <text x={W - PR - 2} y={y(r.v) - 3} textAnchor="end" className={styles.refText}>
            {r.label} {formatMs(r.v)}
          </text>
        </g>
      ))}
    </svg>
  );
}

function LatencyHistogram({ records, t }: { records: UsageRecord[]; t: T }) {
  const lat = records.map((r) => r.LatencyMs).filter((v) => v > 0).sort((a, b) => a - b);
  if (!lat.length) return <Empty t={t} records />;
  const BINS = 12;
  const lo = Math.log10(lat[0]);
  let hi = Math.log10(lat[lat.length - 1]);
  if (hi - lo < 0.01) hi = lo + 1;
  const counts = new Array<number>(BINS).fill(0);
  for (const v of lat) {
    const b = Math.min(BINS - 1, Math.floor(((Math.log10(v) - lo) / (hi - lo)) * BINS));
    counts[b]++;
  }
  const W = 420;
  const H = 170;
  const PL = 30;
  const PR = 10;
  const PT = 18;
  const PB = 22;
  const maxC = Math.max(1, ...counts);
  const bw = (W - PL - PR) / BINS;
  const xv = (v: number) => PL + ((Math.log10(v) - lo) / (hi - lo)) * (W - PL - PR);
  const marks = [
    { label: 'p50', v: quantile(lat, 0.5) },
    { label: 'p95', v: quantile(lat, 0.95) },
    { label: 'p99', v: quantile(lat, 0.99) },
  ];
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className={styles.chartSvg} role="img" aria-label={t('usage.latency_hist_title')}>
      <text x={PL - 6} y={PT + 4} textAnchor="end" className={styles.axisText}>
        {maxC}
      </text>
      <line x1={PL} x2={W - PR} y1={H - PB} y2={H - PB} className={styles.gridLine} />
      {counts.map((c, i) => {
        const h = (c / maxC) * (H - PT - PB);
        return (
          <rect key={i} x={PL + i * bw + 1} y={H - PB - h} width={Math.max(1, bw - 2)} height={h} className={styles.histBar}>
            <title>{`${formatMs(Math.pow(10, lo + (i / BINS) * (hi - lo)))}–${formatMs(Math.pow(10, lo + ((i + 1) / BINS) * (hi - lo)))}: ${c}`}</title>
          </rect>
        );
      })}
      {marks.map((m, i) => (
        <g key={m.label}>
          <line x1={xv(m.v)} x2={xv(m.v)} y1={PT - 4} y2={H - PB} className={styles.refLine} />
          <text x={xv(m.v) + 3} y={PT + i * 11} className={styles.refText}>
            {m.label} {formatMs(m.v)}
          </text>
        </g>
      ))}
      <text x={PL} y={H - 6} className={styles.axisText}>
        {formatMs(lat[0])}
      </text>
      <text x={W - PR} y={H - 6} textAnchor="end" className={styles.axisText}>
        {formatMs(lat[lat.length - 1])} · log
      </text>
    </svg>
  );
}

function rollingMedian(values: number[], win: number): number[] {
  return values.map((_, i) => {
    const slice = values.slice(Math.max(0, i - win + 1), i + 1).sort((a, b) => a - b);
    return quantile(slice, 0.5);
  });
}

function StatusBreakdown({ records, t }: { records: UsageRecord[]; t: T }) {
  if (!records.length) return <Empty t={t} records />;
  const counts = new Map<string, number>();
  for (const r of records) {
    const k = r.Failed ? String(r.FailStatus || 'ERR') : '200';
    counts.set(k, (counts.get(k) || 0) + 1);
  }
  const rows = [...counts.entries()].sort((a, b) => b[1] - a[1]);
  const max = Math.max(1, ...rows.map((r) => r[1]));
  const tone = (k: string) => (k === '200' ? styles.barOk : k.startsWith('4') ? styles.barWarn : styles.barErr);
  return (
    <ul className={styles.barList}>
      {rows.map(([k, c]) => (
        <li key={k}>
          <span className={styles.barKey}>{k}</span>
          <span className={styles.barTrack}>
            <span className={`${styles.barFill} ${tone(k)}`} style={{ width: `${(c / max) * 100}%` }} />
          </span>
          <span className={styles.barNum}>{c}</span>
          <span className={`${styles.barNum} ${styles.dim}`}>{formatPct((c / records.length) * 100, 0)}</span>
        </li>
      ))}
    </ul>
  );
}

function ProviderShare({ data, t }: { data: UsageGroupStat[]; t: T }) {
  const rows = [...data].filter((d) => d.total_tokens > 0).sort((a, b) => b.total_tokens - a.total_tokens);
  const sum = rows.reduce((a, r) => a + r.total_tokens, 0);
  if (!rows.length) return <Empty t={t} />;
  return (
    <div className={styles.treemap}>
      {rows.map((r, i) => {
        const share = r.total_tokens / sum;
        return (
          <div
            key={r.key}
            className={styles.tile}
            style={{ flexGrow: Math.max(share * 100, 4), opacity: Math.max(0.35, 1 - i * 0.12) }}
            title={`${r.key} · ${formatNumber(r.total_tokens)} tok · ${r.requests} req`}
          >
            <span className={styles.tileName}>{r.key || '-'}</span>
            <span className={styles.tilePct}>{formatPct(share * 100)}</span>
            <span className={styles.tileSub}>{formatNumber(r.total_tokens)}</span>
          </div>
        );
      })}
    </div>
  );
}

function CostPanel({ records, t }: { records: UsageRecord[]; t: T }) {
  const sorted = useMemo(() => [...records].sort((a, b) => a.TS.localeCompare(b.TS)), [records]);
  if (!sorted.length) return <Empty t={t} records />;
  const cum: number[] = [];
  for (const r of sorted) cum.push((cum[cum.length - 1] ?? 0) + recordCost(r));
  const acc = cum[cum.length - 1] ?? 0;
  const byModel = new Map<string, number>();
  for (const r of sorted) byModel.set(r.Model, (byModel.get(r.Model) || 0) + recordCost(r));
  const top = [...byModel.entries()].sort((a, b) => b[1] - a[1]).slice(0, 5);
  const maxM = Math.max(1e-9, ...top.map((x) => x[1]));
  return (
    <div className={styles.costPanel}>
      <MiniChart
        ariaLabel={t('usage.cost_cumulative')}
        series={[{ values: cum, kind: 'area', cls: styles.sAccent }]}
        yMax={acc}
        yFormat={formatUsd}
        xLabels={[formatShortTs(sorted[0].TS), formatShortTs(sorted[sorted.length - 1].TS)]}
      />
      <span className={styles.microLabel}>{t('usage.cost_top_models')}</span>
      <ul className={styles.barList}>
        {top.map(([m, c]) => (
          <li key={m}>
            <span className={styles.barKey} title={m}>
              {m}
            </span>
            <span className={styles.barTrack}>
              <span className={`${styles.barFill} ${styles.barAccent}`} style={{ width: `${(c / maxM) * 100}%` }} />
            </span>
            <span className={styles.barNum}>{formatUsd(c)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/* ---------------- leaderboard ---------------- */

type Dimension = 'model' | 'provider' | 'api_key' | 'auth';

function Leaderboard({ data, dimension, t }: { data: UsageGroupStat[]; dimension: Dimension; t: T }) {
  const rows = [...data].sort((a, b) => b.total_tokens - a.total_tokens);
  const sum = rows.reduce((a, r) => a + r.total_tokens, 0) || 1;
  const max = Math.max(1, ...rows.map((r) => r.total_tokens));
  if (!rows.length) return <Empty t={t} />;
  return (
    <div className={styles.tableScroll}>
      <table className={styles.board}>
        <thead>
          <tr>
            <th>#</th>
            <th>{t('usage.col_name')}</th>
            <th className={styles.num}>{t('usage.col_total')}</th>
            <th className={styles.num}>{t('usage.share')}</th>
            <th className={styles.num}>{t('usage.col_requests')}</th>
            <th className={styles.num}>{t('usage.col_failed')}</th>
            <th className={styles.num}>{t('usage.col_avg_latency')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={r.key || i}>
              <td className={styles.rank}>{String(i + 1).padStart(2, '0')}</td>
              <td className={styles.boardName}>
                <span title={r.key}>{dimension === 'api_key' ? maskKey(r.key) : r.key || '-'}</span>
                <span className={styles.inlineBar}>
                  <span style={{ width: `${(r.total_tokens / max) * 100}%` }} />
                </span>
              </td>
              <td className={styles.num}>{formatNumber(r.total_tokens)}</td>
              <td className={styles.num}>{formatPct((r.total_tokens / sum) * 100)}</td>
              <td className={styles.num}>{formatNumber(r.requests)}</td>
              <td className={`${styles.num} ${r.failed > 0 ? styles.textErr : styles.dim}`}>{r.failed}</td>
              <td className={styles.num}>{formatMs(r.avg_latency_ms)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/* ---------------- page ---------------- */

export function UsagePage() {
  const { t } = useTranslation();
  const connectionStatus = useAuthStore((state) => state.connectionStatus);
  const showLogCost = useUsagePrefsStore((state) => state.showLogCost);
  const showLogTokenPie = useUsagePrefsStore((state) => state.showLogTokenPie);
  const setShowLogCost = useUsagePrefsStore((state) => state.setShowLogCost);
  const setShowLogTokenPie = useUsagePrefsStore((state) => state.setShowLogTokenPie);
  const liveTail = useUsagePrefsStore((state) => state.liveTail);
  const setLiveTail = useUsagePrefsStore((state) => state.setLiveTail);

  const [range, setRange] = useState<UsageRange>('24h');
  const [stats, setStats] = useState<UsageStatsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  // Attempt token: only the newest loadStats/loadRecords call may commit state.
  // This makes out-of-order responses (fast typing, flaky upstream) unrepresentable.
  const statsAttemptRef = useRef(0);
  const statsLatestRef = useRef(0);

  const [records, setRecords] = useState<UsageRecord[]>([]);
  const [recordsTotal, setRecordsTotal] = useState(0);
  const [recordsOffset, setRecordsOffset] = useState(0);
  const [recordsLoading, setRecordsLoading] = useState(true);
  const [recordsError, setRecordsError] = useState('');
  const [recordSearch, setRecordSearch] = useState('');
  const [recordFailedOnly, setRecordFailedOnly] = useState(false);
  const [activeDimension, setActiveDimension] = useState<Dimension>('model');
  const [expandedRecord, setExpandedRecord] = useState<string | null>(null);
  const recordsAttemptRef = useRef(0);
  const recordsLatestRef = useRef(0);
  const recordsInFlightRef = useRef(0);

  const disabled = connectionStatus !== 'connected';

  const loadStats = useCallback(async () => {
    const attempt = ++statsLatestRef.current;
    statsAttemptRef.current = attempt;
    setLoading(true);
    setError('');
    try {
      const data = await usageApi.getStats(range);
      if (statsAttemptRef.current !== attempt) return; // superseded
      setStats(data);
      setError('');
    } catch (err) {
      if (statsAttemptRef.current !== attempt) return; // superseded
      setError(err instanceof Error ? err.message : t('notification.refresh_failed'));
      // Keep the previous stats visible so a transient failure does not blank
      // the dashboard; the error box above explains the data may be stale.
    } finally {
      if (statsAttemptRef.current === attempt) {
        setLoading(false);
      }
    }
  }, [range, t]);

  const loadRecords = useCallback(
    async (offset: number, background = false) => {
      if (disabled || (background && recordsInFlightRef.current > 0)) return;
      const attempt = ++recordsLatestRef.current;
      recordsAttemptRef.current = attempt;
      recordsInFlightRef.current++;
      if (!background) {
        setRecordsLoading(true);
        setRecordsError('');
      }
      try {
        const response = await usageApi.getRecords({
          range,
          search: recordSearch || undefined,
          failed: recordFailedOnly ? true : undefined,
          limit: PAGE_SIZE,
          offset,
        });
        if (recordsAttemptRef.current !== attempt) return; // superseded
        setRecords(response.records || []);
        setRecordsTotal(response.total || 0);
        setRecordsOffset(offset);
        setRecordsError('');
      } catch (err) {
        if (recordsAttemptRef.current !== attempt) return; // superseded
        setRecordsError(err instanceof Error ? err.message : t('notification.refresh_failed'));
      } finally {
        recordsInFlightRef.current--;
        if (recordsAttemptRef.current === attempt) {
          setRecordsLoading(false);
        }
      }
    },
    [disabled, range, recordSearch, recordFailedOnly, t]
  );

  useEffect(() => {
    loadStats();
  }, [loadStats]);

  // Debounce record reloads so typing in the search box does not fire one
  // request per keystroke. The attempt token in loadRecords still guards
  // against out-of-order commits for whatever does get sent.
  useEffect(() => {
    const timer = window.setTimeout(() => {
      loadRecords(0);
    }, 250);
    return () => {
      window.clearTimeout(timer);
      recordsAttemptRef.current = ++recordsLatestRef.current;
    };
  }, [loadRecords]);

  useEffect(() => {
    if (!liveTail || disabled || recordsOffset !== 0) return;
    let stopped = false;
    let timer: number;
    const poll = async () => {
      if (document.visibilityState === 'visible') {
        await loadRecords(0, true);
      }
      if (!stopped) timer = window.setTimeout(poll, LIVE_TAIL_INTERVAL_MS);
    };
    timer = window.setTimeout(poll, LIVE_TAIL_INTERVAL_MS);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [liveTail, disabled, recordsOffset, loadRecords]);

  useHeaderRefresh(
    useCallback(() => {
      void loadStats();
      void loadRecords(recordsOffset);
    }, [loadStats, loadRecords, recordsOffset])
  );

  const dimensionData = useMemo(() => {
    if (!stats) return [];
    const pick = (data: UsageGroupStat[] | undefined) => data || [];
    switch (activeDimension) {
      case 'provider':
        return pick(stats.by_provider);
      case 'api_key':
        return pick(stats.by_api_key);
      case 'auth':
        return pick(stats.by_auth);
      case 'model':
      default:
        return pick(stats.by_model);
    }
  }, [stats, activeDimension]);

  const successRate =
    stats && stats.summary.total_requests > 0
      ? (stats.summary.succeeded_requests / stats.summary.total_requests) * 100
      : -1;

  /* ---- presentation-only derivations ---- */
  const pageCost = useMemo(() => records.reduce((a, r) => a + recordCost(r), 0), [records]);
  const tpsSeries = useMemo(() => {
    const pts = records
      .filter((r) => r.TPS != null && Number.isFinite(r.TPS) && (r.TPS as number) >= 0)
      .sort((a, b) => a.TS.localeCompare(b.TS));
    const vals = pts.map((r) => r.TPS as number);
    return { pts, vals, median: rollingMedian(vals, 5) };
  }, [records]);
  const series = stats?.series || [];
  const errorRates = series.map((p) => (p.requests > 0 ? (p.failed / p.requests) * 100 : 0));
  const liveOn = liveTail && !disabled && recordsOffset === 0;
  const sampleNote = <span className={styles.dim}>n={records.length}</span>;

  return (
    <div className={styles.container}>
      <div className={styles.topBar}>
        <div>
          <h1 className={styles.pageTitle}>{t('usage.title')}</h1>
          <p className={styles.description}>{t('usage.description')}</p>
        </div>
        <div className={styles.controls}>
          <div className={styles.rangeButtons}>
            {RANGES.map((r) => (
              <button
                key={r}
                type="button"
                className={`${styles.rangeButton} ${range === r ? styles.rangeButtonActive : ''}`}
                onClick={() => setRange(r)}
                disabled={disabled}
              >
                {t(`usage.range_${r}`)}
              </button>
            ))}
          </div>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              void loadStats();
              void loadRecords(recordsOffset);
            }}
            disabled={disabled || loading}
          >
            <IconRefreshCw size={14} />
          </Button>
        </div>
      </div>

      {error && (
        <div className={styles.errorBox}>
          <IconAlertTriangle size={16} /> {error}
        </div>
      )}

      {loading && !stats ? (
        <div className={styles.grid}>
          <div className={`${styles.skeleton} ${styles.span12}`} style={{ height: 200 }} />
          <div className={`${styles.skeleton} ${styles.span8}`} style={{ height: 300 }} />
          <div className={`${styles.skeleton} ${styles.span4}`} style={{ height: 300 }} />
        </div>
      ) : stats ? (
        <div className={styles.grid}>
          <Hero stats={stats} successRate={successRate} pageCost={pageCost} recordCount={records.length} t={t} />

          <Panel span={8} label={t('usage.chart_title')}>
            {series.length ? (
              <MainChart points={series} bucketSeconds={stats.bucket_seconds} t={t} />
            ) : (
              <Empty t={t} />
            )}
          </Panel>
          <div className={`${styles.stack} ${styles.span4}`}>
            <Panel label={t('usage.donut_title')}>
              <CompositionBar summary={stats.summary} t={t} />
            </Panel>
            <Panel label={t('usage.heatmap_title')}>
              {series.length ? <Heatmap series={series} t={t} /> : <Empty t={t} />}
            </Panel>
            <Panel label={t('usage.cache_title')}>
              <CacheGauge summary={stats.summary} t={t} />
            </Panel>
          </div>

          <Panel span={6} label={t('usage.scatter_title')} extra={sampleNote}>
            <LatencyScatter records={records} t={t} />
          </Panel>
          <Panel
            span={6}
            label={t('usage.breakdown_title')}
            extra={
              <div className={styles.tabs}>
                {(['model', 'provider', 'api_key', 'auth'] as const).map((d) => (
                  <button
                    key={d}
                    type="button"
                    className={`${styles.tab} ${activeDimension === d ? styles.tabActive : ''}`}
                    onClick={() => setActiveDimension(d)}
                  >
                    {t(`usage.dim_${d}`)}
                  </button>
                ))}
              </div>
            }
          >
            <Leaderboard data={dimensionData} dimension={activeDimension} t={t} />
          </Panel>

          <Panel span={4} label={t('usage.latency_hist_title')} extra={sampleNote}>
            <LatencyHistogram records={records} t={t} />
          </Panel>
          <Panel span={4} label={t('usage.error_rate_title')}>
            {series.length ? (
              <MiniChart
                ariaLabel={t('usage.error_rate_title')}
                series={[{ values: errorRates, kind: 'area', cls: styles.sErr }]}
                yMax={Math.max(5, ...errorRates)}
                yFormat={(v) => formatPct(v, 0)}
                xLabels={[
                  bucketLabel(series[0].bucket, stats.bucket_seconds),
                  bucketLabel(series[series.length - 1].bucket, stats.bucket_seconds),
                ]}
              />
            ) : (
              <Empty t={t} />
            )}
          </Panel>
          <Panel
            span={4}
            label={t('usage.tps_title')}
            extra={
              <span className={styles.legendInline}>
                <i className={styles.swIn} /> TPS <i className={styles.swOut} /> {t('usage.tps_median')}
              </span>
            }
          >
            {tpsSeries.vals.length ? (
              <MiniChart
                ariaLabel={t('usage.tps_title')}
                series={[
                  { values: tpsSeries.vals, kind: 'dots', cls: styles.dotAccent },
                  { values: tpsSeries.median, kind: 'line', cls: styles.sMuted },
                ]}
                yMax={Math.max(1, ...tpsSeries.vals)}
                yFormat={(v) => v.toFixed(0)}
                xLabels={[
                  formatShortTs(tpsSeries.pts[0].TS),
                  formatShortTs(tpsSeries.pts[tpsSeries.pts.length - 1].TS),
                ]}
              />
            ) : (
              <Empty t={t} records />
            )}
          </Panel>

          <Panel span={4} label={t('usage.cost_title')} extra={sampleNote}>
            <CostPanel records={records} t={t} />
          </Panel>
          <Panel span={4} label={t('usage.provider_share_title')}>
            <ProviderShare data={stats.by_provider || []} t={t} />
          </Panel>
          <Panel span={4} label={t('usage.status_title')} extra={sampleNote}>
            <StatusBreakdown records={records} t={t} />
          </Panel>

          {/* Request log */}
          <Panel
            span={12}
            className={styles.logPanel}
            label={
              <>
                {liveOn && (
                  <span className={styles.live}>
                    <span className={styles.liveDot} /> {t('usage.live')}
                  </span>
                )}
                {t('usage.records_title')}
                {recordsTotal > 0 && <span className={styles.count}>{formatNumber(recordsTotal)}</span>}
              </>
            }
            extra={
              <div className={styles.recordsControls}>
                <span title={t('usage.live_tail_hint')}>
                  <ToggleSwitch
                    checked={liveTail}
                    onChange={setLiveTail}
                    disabled={disabled}
                    label={t('usage.live_tail')}
                    ariaLabel={t('usage.live_tail')}
                  />
                </span>
                {liveTail && recordsOffset > 0 && (
                  <span className={styles.dim}>{t('usage.live_tail_paused')}</span>
                )}
                <div className={styles.searchWrap}>
                  <Input
                    placeholder={t('usage.search_placeholder')}
                    value={recordSearch}
                    onChange={(e) => setRecordSearch(e.target.value)}
                  />
                  <IconSearch size={14} />
                </div>
                <label className={styles.checkboxLabel}>
                  <input
                    type="checkbox"
                    checked={recordFailedOnly}
                    onChange={(e) => setRecordFailedOnly(e.target.checked)}
                  />
                  {t('usage.failed_only')}
                </label>
                <ToggleSwitch
                  checked={showLogCost}
                  onChange={setShowLogCost}
                  label={t('usage.show_cost')}
                  ariaLabel={t('usage.show_cost')}
                />
                <ToggleSwitch
                  checked={showLogTokenPie}
                  onChange={setShowLogTokenPie}
                  label={t('usage.show_token_pie')}
                  ariaLabel={t('usage.show_token_pie')}
                />
              </div>
            }
          >
            {recordsError && <div className={styles.errorBox}>{recordsError}</div>}
            {recordsLoading ? (
              <div className={styles.loadingWrap}>
                <LoadingSpinner />
              </div>
            ) : records.length === 0 ? (
              <Empty t={t} records />
            ) : (
              <>
                <div className={styles.logScroll}>
                  <table className={styles.log}>
                    <thead>
                      <tr>
                        <th className={styles.stripeCol} aria-hidden="true" />
                        <th>{t('usage.col_time')}</th>
                        <th>{t('usage.col_model')}</th>
                        <th>{t('usage.col_provider')}</th>
                        <th>{t('usage.col_key')}</th>
                        <th>{t('usage.col_endpoint')}</th>
                        <th className={styles.num}>{t('usage.col_tokens')}</th>
                        {showLogCost && <th className={styles.num}>{t('usage.col_cost')}</th>}
                        <th className={styles.num}>{t('usage.col_latency')}</th>
                        <th className={styles.num} title={t('usage.tps_hint')}>
                          {t('usage.col_tps')}
                        </th>
                        <th className={styles.num}>{t('usage.col_status')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {records.map((r, i) => {
                        const rowKey = `${r.RequestID}-${i}`;
                        const expanded = expandedRecord === rowKey;
                        const toggle = () => setExpandedRecord(expanded ? null : rowKey);
                        const cost = estimateRequestCost(r.Model, r.InputTokens, r.OutputTokens, r.ReasoningTokens);
                        return (
                          <Fragment key={rowKey}>
                            <tr
                              className={`${styles.logRow} ${r.Failed ? styles.logRowFail : ''} ${expanded ? styles.logRowOpen : ''}`}
                              tabIndex={0}
                              aria-expanded={expanded}
                              onClick={toggle}
                              onKeyDown={(e) => {
                                if (e.key === 'Enter' || e.key === ' ') {
                                  e.preventDefault();
                                  toggle();
                                }
                              }}
                            >
                              <td className={`${styles.stripe} ${r.Failed ? styles.stripeErr : styles.stripeOk}`} />
                              <td className={styles.dim}>{formatTs(r.TS)}</td>
                              <td className={styles.truncate} title={r.Alias !== r.Model ? `${r.Alias} → ${r.Model}` : r.Model}>
                                {r.Model}
                              </td>
                              <td>{r.Provider || '-'}</td>
                              <td
                                className={`${styles.dim} ${styles.truncate}`}
                                title={`Upstream: ${(r.Source || '').trim() || '-'}\nClient key: ${r.APIKey || '-'}`}
                              >
                                {formatUpstreamCredential(r.Source, r.APIKey)}
                                </td>
                              <td className={`${styles.truncate} ${styles.dim}`} title={r.Endpoint}>
                                {r.Endpoint || '-'}
                              </td>
                              <td className={styles.num}>
                                {formatNumber(r.TotalTokens)}
                                {showLogTokenPie && (
                                  <span className={styles.tokMini}>
                                    <span className={styles.tokIn}>{formatNumber(r.InputTokens)}</span>/
                                    <span className={styles.tokOut}>{formatNumber(r.OutputTokens)}</span>
                                  </span>
                                )}
                              </td>
                              {showLogCost && (
                                <td
                                  className={`${styles.num} ${cost.estimated ? styles.dim : ''}`}
                                  title={t(cost.estimated ? 'usage.cost_estimated_hint' : 'usage.cost_hint')}
                                >
                                  {cost.free ? t('usage.cost_free') : formatUsd(cost.cost)}
                                </td>
                              )}
                              <td className={styles.num}>
                                <span className={`${styles.badge} ${styles[`lat-${latencyTone(r.LatencyMs)}`]}`}>
                                  {formatMs(r.LatencyMs)}
                                </span>
                              </td>
                              <td className={styles.num} title={t('usage.tps_hint')}>
                                {formatTPS(r.TPS)}
                                {r.TPS != null && r.TPSBasis === 'end-to-end' && (
                                  <small title={t('usage.tps_estimate_hint')}> ≈</small>
                                )}
                              </td>
                              <td className={styles.num}>
                                <span className={`${styles.badge} ${r.Failed ? styles.badgeErr : styles.badgeOk}`}>
                                  {r.Failed ? r.FailStatus || 'ERR' : '200'}
                                </span>
                              </td>
                            </tr>
                            {expanded && (
                              <tr className={styles.detailRow}>
                                <td className={`${styles.stripe} ${r.Failed ? styles.stripeErr : styles.stripeOk}`} />
                                <td colSpan={showLogCost ? 10 : 9}>
                                  <dl className={styles.detailGrid}>
                                    <div>
                                      <dt>{t('usage.detail_request_id')}</dt>
                                      <dd>{r.RequestID || '-'}</dd>
                                    </div>
                                    <div>
                                      <dt>{t('usage.detail_alias')}</dt>
                                      <dd>
                                        {r.Alias || '-'} → {r.Model || '-'}
                                      </dd>
                                    </div>
                                  <div className={styles.detailWide}>
                                    <dt>{t('usage.col_endpoint')}</dt>
                                    <dd>{r.Endpoint || '-'}</dd>
                                  </div>
                                  <div>
                                    <dt>{t('usage.detail_credential')}</dt>
                                    <dd>{(r.Source || '').trim() || '-'}</dd>
                                  </div>
                                  <div>
                                    <dt>{t('usage.detail_client_key')}</dt>
                                    <dd>{maskKey(r.APIKey)}</dd>
                                  </div>
                                    <div>
                                      <dt>{t('usage.col_tokens')}</dt>
                                      <dd>
                                        in {r.InputTokens} · out {r.OutputTokens} · reasoning {r.ReasoningTokens} · cached{' '}
                                        {r.CachedTokens} · total {r.TotalTokens}
                                      </dd>
                                    </div>
                                    <div>
                                      <dt>{t('usage.detail_tps_basis')}</dt>
                                      <dd>
                                        {formatTPS(r.TPS)} tok/s · {r.TPSBasis || '—'} · {t('usage.kpi_ttft')} {formatMs(r.TTFtMs)}
                                      </dd>
                                    </div>
                                    {r.Failed && (
                                      <div className={styles.detailWide}>
                                        <dt>
                                          {t('usage.col_status')} {r.FailStatus || 'ERR'}
                                        </dt>
                                        <dd>
                                          <pre className={styles.failBody}>{r.FailBody || '-'}</pre>
                                        </dd>
                                      </div>
                                    )}
                                  </dl>
                                </td>
                              </tr>
                            )}
                          </Fragment>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
                <div className={styles.pagination}>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={recordsOffset === 0 || recordsLoading}
                    onClick={() => loadRecords(Math.max(0, recordsOffset - PAGE_SIZE))}
                  >
                    <IconChevronLeft size={14} /> {t('usage.prev')}
                  </Button>
                  <span className={styles.dim}>
                    {recordsOffset + 1} - {Math.min(recordsOffset + records.length, recordsTotal)} /{' '}
                    {formatNumber(recordsTotal)}
                  </span>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={recordsOffset + records.length >= recordsTotal || recordsLoading}
                    onClick={() => loadRecords(recordsOffset + PAGE_SIZE)}
                  >
                    {t('usage.next')} <IconChevronRight size={14} />
                  </Button>
                </div>
              </>
            )}
          </Panel>
        </div>
      ) : (
        <div className={styles.loadingWrap}>
          <LoadingSpinner />
        </div>
      )}
    </div>
  );
}
