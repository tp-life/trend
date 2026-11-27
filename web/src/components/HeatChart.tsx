import { useEffect, useRef } from 'react'
import * as echarts from 'echarts/core'
import { BarChart, LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import type { TimelinePoint } from '../lib/types'
import { formatDate, formatPercent, formatScore } from '../lib/format'

echarts.use([LineChart, BarChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

export function HeatChart({ points }: { points: TimelinePoint[] }) {
  const container = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    if (!container.current || points.length === 0) return
    const chart = echarts.init(container.current, undefined, { renderer: 'canvas' })
    const labels = points.map((p) => formatDate(p.captured_at))
    chart.setOption({
      animationDuration: 500,
      color: ['#d97706', '#0f766e', '#94a3b8'],
      tooltip: {
        trigger: 'axis',
        backgroundColor: 'rgba(13, 23, 38, 0.94)',
        borderWidth: 0,
        textStyle: { color: '#e7eef8', fontSize: 12 },
        formatter: (params: unknown) => {
          const rows = params as Array<{
            dataIndex: number
            seriesName: string
            value: number
            marker: string
          }>
          if (!rows.length) return ''
          const point = points[rows[0].dataIndex]
          const lines = [
            `<div style="font-weight:600;margin-bottom:4px">${formatDate(point.captured_at)}</div>`,
            `热度：${formatScore(point.hot_score)}　趋势：${formatScore(point.trend_score)}`,
            `增长：${point.growth === null ? '数据不足' : formatPercent(point.growth)}`,
            `来源：${point.source_count}　内容：${point.item_count}`,
            `数据质量：${point.data_quality}`,
          ]
          return lines.join('<br/>')
        },
      },
      legend: {
        top: 2,
        right: 4,
        itemWidth: 10,
        itemHeight: 8,
        textStyle: { color: '#6b7789', fontSize: 11 },
      },
      grid: { left: 38, right: 40, top: 34, bottom: 26 },
      xAxis: {
        type: 'category',
        data: labels,
        boundaryGap: true,
        axisLine: { lineStyle: { color: '#e3e9f1' } },
        axisTick: { show: false },
        axisLabel: { color: '#8b95a7', fontSize: 10, hideOverlap: true },
      },
      yAxis: [
        {
          type: 'value',
          min: 0,
          max: 1,
          splitNumber: 4,
          axisLabel: { color: '#8b95a7', fontSize: 10 },
          splitLine: { lineStyle: { color: '#eef2f7' } },
        },
        {
          type: 'value',
          min: 0,
          splitNumber: 4,
          axisLabel: { color: '#8b95a7', fontSize: 10 },
          splitLine: { show: false },
        },
      ],
      series: [
        {
          name: '条目数',
          type: 'bar',
          yAxisIndex: 1,
          barMaxWidth: 18,
          itemStyle: { color: 'rgba(148, 163, 184, 0.22)', borderRadius: [3, 3, 0, 0] },
          data: points.map((p) => p.item_count),
        },
        {
          name: '热度',
          type: 'line',
          smooth: true,
          symbol: 'circle',
          symbolSize: 5,
          lineStyle: { width: 2.2 },
          areaStyle: { color: 'rgba(217, 119, 6, 0.07)' },
          connectNulls: false,
          data: points.map((p) => p.hot_score),
        },
        {
          name: '趋势',
          type: 'line',
          smooth: true,
          symbol: 'circle',
          symbolSize: 4,
          lineStyle: { width: 1.8, type: 'dashed' },
          connectNulls: false,
          data: points.map((p) => p.trend_score),
        },
      ],
    })
    const observer = new ResizeObserver(() => chart.resize())
    observer.observe(container.current)
    return () => {
      observer.disconnect()
      chart.dispose()
    }
  }, [points])

  if (points.length === 0) {
    return (
      <div className="chart-empty">
        <div>
          <strong>暂无热度快照</strong>
          <div style={{ marginTop: 4 }}>采集运行后，快照任务会在这里绘制趋势曲线。</div>
        </div>
      </div>
    )
  }
  return <div className="chart-box" ref={container} />
}
