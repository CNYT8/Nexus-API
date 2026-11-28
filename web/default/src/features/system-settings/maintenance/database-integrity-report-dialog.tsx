/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatTimestampToDate } from '@/lib/format'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import type { DatabaseIntegrityReport } from '../types'
import {
  downloadIntegrityReport,
  formatIntegrityValue,
  getIntegrityView,
  integrityStatusLabels,
} from './database-integrity'

const statusColors: Record<string, string> = {
  passed: 'text-green-600 dark:text-green-400',
  warning: 'text-amber-600 dark:text-amber-400',
  failed: 'text-destructive',
  error: 'text-destructive',
  incomplete: 'text-muted-foreground',
  skipped: 'text-muted-foreground',
  unsupported: 'text-muted-foreground',
}

type Props = {
  report: DatabaseIntegrityReport | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function DatabaseIntegrityReportDialog({
  report,
  open,
  onOpenChange,
}: Props) {
  const { t } = useTranslation()
  const [pagination, setPagination] = useState<{
    report: DatabaseIntegrityReport | null
    page: number
  }>({ report: null, page: 1 })
  if (!report) return null
  const { checks, legacy, status, summary } = getIntegrityView(report)
  const pageSize = 20
  const pageCount = Math.max(1, Math.ceil(checks.length / pageSize))
  const page =
    pagination.report === report ? Math.min(pagination.page, pageCount) : 1
  const changePage = (nextPage: number) =>
    setPagination({ report, page: nextPage })
  const visibleChecks = checks.slice((page - 1) * pageSize, page * pageSize)
  const value = formatIntegrityValue
  const time = (seconds?: number) =>
    typeof seconds === 'number' && seconds > 0
      ? formatTimestampToDate(seconds)
      : '—'
  const statusLabel = (code: string) =>
    integrityStatusLabels[code]
      ? t(integrityStatusLabels[code])
      : `${t('未知状态')} (${value(code)})`
  const overview: [string, unknown][] = [
    [t('运行编号'), report.run_id],
    [t('开始时间'), time(report.checked_at)],
    [t('完成时间'), time(report.completed_at)],
    [t('耗时（毫秒）'), report.duration_ms],
    [t('主库类型'), report.main_dialect],
    [t('日志库类型'), report.log_dialect],
    [
      t('日志库位置'),
      typeof report.separate_log_db === 'boolean'
        ? report.separate_log_db
          ? t('独立日志库')
          : t('共用主库')
        : '—',
    ],
    [
      t('已检查表数 / 总表数'),
      `${value(report.checked_tables)} / ${value(report.total_tables)}`,
    ],
    [
      t('服务器报告'),
      typeof report.persisted === 'boolean'
        ? report.persisted
          ? t('已保存')
          : t('未保存')
        : '—',
    ],
  ]
  const exportReport = () => {
    try {
      downloadIntegrityReport(report)
    } catch {
      toast.error(t('报告导出失败'))
    }
  }
  const logBlocks: [string, string[] | undefined][] = [
    [t('异常详情'), report.issues],
    [t('警告与兼容性提示'), report.warnings],
    [t('检测日志'), report.logs],
  ]

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-h-[85vh] overflow-x-hidden overflow-y-auto sm:max-w-4xl'>
        <DialogHeader>
          <DialogTitle>{t('数据库完整性检查报告')}</DialogTitle>
          <DialogDescription>
            {t('仅反映本次已执行的检查，不代表所有数据或功能均已验证。')}
          </DialogDescription>
        </DialogHeader>
        <div className='min-w-0 space-y-4 text-sm [overflow-wrap:anywhere]'>
          <p className={statusColors[status]}>{statusLabel(status)}</p>
          {legacy && <p>{t('旧版报告未提供逐项检查和完整统计。')}</p>}
          {report.truncated && (
            <p className={statusColors.warning}>
              {t('报告内容已截断，请结合服务器日志排查。')}
            </p>
          )}
          <dl className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
            {overview.map(([label, content]) => (
              <div key={label} className='min-w-0'>
                <dt className='text-muted-foreground'>{label}</dt>
                <dd>{value(content)}</dd>
              </div>
            ))}
          </dl>
          <section className='space-y-2'>
            <h4 className='font-medium'>{t('检查汇总')}</h4>
            <div className='flex flex-wrap gap-2'>
              {summary.map(({ code, count }) => (
                <span
                  key={code}
                  className={`rounded-md border px-2 py-1 ${statusColors[code]}`}
                >
                  {statusLabel(code)}: {value(count)}
                </span>
              ))}
            </div>
          </section>
          <section className='min-w-0 space-y-3'>
            <h4 className='font-medium'>
              {t('逐项检查')} ({checks.length})
            </h4>
            {pageCount > 1 && (
              <div className='flex flex-wrap items-center gap-2'>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={page <= 1}
                  onClick={() => changePage(page - 1)}
                >
                  {t('上一页')}
                </Button>
                <span>
                  {page} / {pageCount}
                </span>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={page >= pageCount}
                  onClick={() => changePage(page + 1)}
                >
                  {t('下一页')}
                </Button>
              </div>
            )}
            {checks.length === 0 && <p>{t('未返回逐项检查。')}</p>}
            {visibleChecks.map((check, index) => {
              const fields: [string, unknown][] = [
                [t('数据库'), check.database],
                [t('数据表'), check.table],
                [t('对象'), check.object],
                [t('预期值'), check.expected],
                [t('实际值'), check.actual],
                [t('异常数量'), check.count],
                [t('已检查行数'), check.rows_checked],
                [t('检查信息'), check.message],
              ]
              return (
                <article key={index} className='min-w-0 rounded-lg border p-3'>
                  <div className='mb-2 flex flex-wrap items-center gap-2'>
                    <strong>{value(check.check)}</strong>
                    <span
                      className={
                        statusColors[check.status] || 'text-muted-foreground'
                      }
                    >
                      {statusLabel(check.status)}
                    </span>
                  </div>
                  <dl className='grid grid-cols-1 gap-2 sm:grid-cols-2'>
                    {fields
                      .filter(
                        ([, content]) =>
                          content !== undefined &&
                          content !== null &&
                          content !== ''
                      )
                      .map(([label, content]) => (
                        <div key={label} className='min-w-0'>
                          <dt className='text-muted-foreground'>{label}</dt>
                          <dd className='whitespace-pre-wrap'>
                            {value(content)}
                          </dd>
                        </div>
                      ))}
                  </dl>
                </article>
              )
            })}
          </section>
          {(summary.some(
            ({ code, count }) =>
              code === 'warning' && count !== null && count > 0
          ) ||
            (report.warnings?.length ?? 0) > 0) && (
            <p>{t('警告可能涉及兼容性或其他风险，请逐项核实。')}</p>
          )}
          {logBlocks.map(([label, lines]) => (
            <section key={label} className='min-w-0 space-y-2'>
              <h4 className='font-medium'>{label}</h4>
              <pre className='bg-muted m-0 max-h-64 overflow-auto rounded-lg p-3 font-mono text-xs [overflow-wrap:anywhere] whitespace-pre-wrap'>
                {Array.isArray(lines) && lines.length > 0
                  ? lines.join('\n')
                  : '—'}
              </pre>
            </section>
          ))}
        </div>
        <DialogFooter>
          <Button type='button' variant='secondary' onClick={exportReport}>
            {t('导出报告 JSON')}
          </Button>
          <Button type='button' onClick={() => onOpenChange(false)}>
            {t('关闭')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
