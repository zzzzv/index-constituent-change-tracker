/** ECharts 按需注册与共享样式。 */

import { BarChart, LineChart } from 'echarts/charts'
import {
  DataZoomComponent,
  GridComponent,
  LegendComponent,
  MarkAreaComponent,
  MarkLineComponent,
  TitleComponent,
  TooltipComponent,
} from 'echarts/components'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'

use([
  CanvasRenderer,
  LineChart,
  BarChart,
  GridComponent,
  TooltipComponent,
  LegendComponent,
  TitleComponent,
  MarkAreaComponent,
  MarkLineComponent,
  DataZoomComponent,
])

export const palette = {
  brand: '#2B6CF6',
  teal: '#0EA5A4',
  amber: '#F59E0B',
  violet: '#7C3AED',
  rose: '#E11D48',
  ink: '#0F172A',
  soft: '#475569',
  axis: '#94A3B8',
  line: '#E6EDF7',
  simulation: '#2B6CF6',
  benchmark: '#94A3B8',
  added: '#D93F3F',
  removed: '#12A150',
}

export const tooltipStyle = {
  backgroundColor: 'rgba(255,255,255,0.97)',
  borderColor: '#E6EDF7',
  borderWidth: 1,
  padding: [10, 12] as [number, number],
  extraCssText: 'box-shadow:0 12px 32px -18px rgba(15,23,42,.4);border-radius:10px;',
  textStyle: { color: palette.ink, fontSize: 12 },
}

export const axisLabelStyle = {
  color: palette.axis,
  fontSize: 11,
}

export const crosshair = {
  axisPointer: {
    type: 'line' as const,
    lineStyle: { color: 'rgba(43,108,246,0.45)', width: 1, type: 'solid' as const },
  },
}

export const gridBase = {
  left: 8,
  right: 16,
  top: 44,
  bottom: 8,
  containLabel: true,
}

export const seriesColors = [
  '#2B6CF6',
  '#0EA5A4',
  '#F59E0B',
  '#7C3AED',
  '#E11D48',
  '#0891B2',
  '#65A30D',
  '#DB2777',
  '#4F46E5',
  '#CA8A04',
  '#059669',
  '#9333EA',
  '#DC2626',
  '#2563EB',
  '#0D9488',
]
