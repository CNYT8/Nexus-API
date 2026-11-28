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
import type {
  DatabaseIntegrityCheckStatus,
  DatabaseIntegrityReport,
} from '../types'

export const integrityStatusLabels: Record<string, string> = {
  passed: '检查通过',
  warning: '存在警告',
  failed: '检查失败',
  incomplete: '检查未完成',
  error: '检查异常',
  skipped: '检查已跳过',
  unsupported: '检查不支持',
}

export function getIntegrityView(report: DatabaseIntegrityReport) {
  const checks = Array.isArray(report.checks) ? report.checks : []
  const legacy = !Array.isArray(report.checks)
  const status =
    report.status &&
    ['passed', 'warning', 'failed', 'incomplete'].includes(report.status)
      ? report.status
      : legacy && typeof report.healthy === 'boolean'
        ? !report.healthy
          ? 'failed'
          : report.warnings?.length
            ? 'warning'
            : 'passed'
        : 'incomplete'
  const codes: DatabaseIntegrityCheckStatus[] = [
    'passed',
    'error',
    'warning',
    'skipped',
    'unsupported',
  ]
  const summary = codes.map((code) => ({
    code,
    count:
      typeof report.summary?.[code] === 'number'
        ? report.summary[code]
        : legacy
          ? null
          : checks.filter((check) => check.status === code).length,
  }))
  return { checks, legacy, status, summary }
}

export function formatIntegrityValue(value: unknown): string {
  if (value === undefined || value === null || value === '') return '—'
  return typeof value === 'object' ? JSON.stringify(value) : String(value)
}

export function downloadIntegrityReport(report: DatabaseIntegrityReport) {
  // Export the original payload, not the derived view or only visible checks.
  const id = String(report.run_id || report.checked_at || 'legacy').replace(
    /[^a-zA-Z0-9_-]/g,
    '_'
  )
  const blob = new Blob([JSON.stringify(report, null, 2)], {
    type: 'application/json;charset=utf-8',
  })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `database-integrity-${id}.json`
  document.body.appendChild(link)
  try {
    link.click()
  } finally {
    link.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}
