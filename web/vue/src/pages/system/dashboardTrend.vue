<template>
  <section class="trend-panel" aria-labelledby="trend-heading">
    <h2 id="trend-heading">近 7 天执行趋势</h2>
    <p v-if="!days.length" class="trend-note">暂无趋势数据。</p>
    <template v-else>
      <p class="trend-note">{{ days[0].date }} 至 {{ days.at(-1).date }}（{{ timezone }}），含今天截至当前的记录；短横线表示 0 次。</p>
      <ul class="trend-legend" aria-label="图例">
        <li v-for="series in seriesList" :key="series.key"><span :class="`legend-${series.key}`" aria-hidden="true"></span>{{ series.label }}</li>
      </ul>
      <svg class="trend-chart" viewBox="0 0 428 165" role="img" aria-labelledby="trend-chart-title" aria-describedby="trend-chart-description">
        <title id="trend-chart-title">近 7 天执行趋势图</title>
        <desc id="trend-chart-description">按日期并排显示执行总次数、成功和失败次数；具体数值见下方数据表。</desc>
        <defs>
          <pattern id="trend-stripes" width="4" height="4" patternUnits="userSpaceOnUse">
            <rect width="4" height="4" fill="#c4f0df" />
            <path d="M-1 1L1 -1M0 4L4 0M3 5L5 3" stroke="#087454" stroke-width="1.4" />
          </pattern>
        </defs>
        <g v-for="tick in ticks" :key="tick">
          <line x1="42" x2="421" :y1="y(tick)" :y2="y(tick)" stroke="#ccd6e5" />
          <text x="36" :y="y(tick) + 3" text-anchor="end">{{ compactNumber.format(tick) }}</text>
        </g>
        <g v-for="(day, dayIndex) in days" :key="day.date">
          <g v-for="(series, seriesIndex) in seriesList" :key="series.key">
            <rect v-if="day[series.key] > 0" :x="barX(dayIndex, seriesIndex)" :y="y(day[series.key])" width="9" :height="y(0) - y(day[series.key])" :fill="series.fill" :stroke="series.stroke" />
            <line v-else class="trend-zero" :x1="barX(dayIndex, seriesIndex)" :x2="barX(dayIndex, seriesIndex) + 9" :y1="y(0)" :y2="y(0)" :stroke="series.stroke" stroke-width="2.5" />
          </g>
          <text :x="barX(dayIndex, 1) + 4.5" y="156" text-anchor="middle">{{ day.date.slice(5) }}</text>
        </g>
      </svg>
      <details class="trend-details">
        <summary>查看每日执行数据</summary>
        <table>
          <caption>按日期的执行次数（{{ timezone }}）</caption>
          <thead><tr><th scope="col">日期</th><th v-for="series in seriesList" :key="series.key" scope="col">{{ series.label }}</th></tr></thead>
          <tbody>
            <tr v-for="(day, index) in days" :key="day.date">
              <th scope="row"><time :datetime="day.date">{{ day.date }}</time><span v-if="index === days.length - 1">（今天）</span></th>
              <td v-for="series in seriesList" :key="series.key">{{ day[series.key] }}</td>
            </tr>
          </tbody>
        </table>
      </details>
    </template>
  </section>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({ trend: Array, timezone: String })
const seriesList = [
  {key: 'runs', label: '总次数', fill: '#315be8', stroke: '#315be8'},
  {key: 'success', label: '成功', fill: 'url(#trend-stripes)', stroke: '#087454'},
  {key: 'failure', label: '失败', fill: '#fff', stroke: '#aa3528'}
]
const compactNumber = new Intl.NumberFormat('zh-CN', {notation: 'compact', maximumFractionDigits: 1})
const days = computed(() => (props.trend || []).map(day => ({
  date: day.date, runs: day.runs, success: day.by_status.success, failure: day.by_status.failure
})))
const max = computed(() => Math.max(1, ...days.value.flatMap(day => seriesList.map(({key}) => day[key]))))
const ticks = computed(() => [0, ...new Set([Math.ceil(max.value / 2), max.value])])
const y = value => 135 - value * 110 / max.value
const barX = (dayIndex, seriesIndex) => 50 + dayIndex * 54 + seriesIndex * 13
</script>

<style scoped>
.trend-panel { background: var(--el-bg-color); border: 1px solid var(--el-border-color-light); border-radius: 8px; padding: 16px; min-width: 0; }
h2 { margin: 0; font-size: 17px; }
.trend-note { color: var(--el-text-color-regular); font-size: 13px; }
.trend-legend { display: flex; flex-wrap: wrap; gap: 8px 20px; margin: 14px 0 0; padding: 0; list-style: none; }
.trend-legend li { display: flex; align-items: center; gap: 6px; }
.trend-legend span { width: 12px; height: 12px; }
.legend-runs { background: #315be8; }
.legend-success { border: 1px solid #087454; background: repeating-linear-gradient(135deg, #c4f0df 0 2px, #087454 2px 3px); }
.legend-failure { border: 1px solid #aa3528; }
.trend-chart { display: block; width: 100%; max-width: 840px; margin: auto; }
.trend-chart text { font-size: 11px; fill: #465369; }
.trend-details summary { cursor: pointer; width: fit-content; color: #2145be; font-weight: 650; }
.trend-details summary:focus-visible { outline: 2px solid currentColor; outline-offset: 3px; }
.trend-details table { width: 100%; max-width: 840px; border-collapse: collapse; table-layout: fixed; margin-top: 10px; }
.trend-details caption { text-align: left; color: var(--el-text-color-regular); font-size: 13px; }
.trend-details th, .trend-details td { text-align: end; padding: 6px 3px; border-bottom: 1px solid var(--el-border-color-light); overflow-wrap: anywhere; }
.trend-details th:first-child { text-align: start; width: 37%; }
</style>
