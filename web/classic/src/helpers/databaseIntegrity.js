/*
Copyright (C) 2025 QuantumNous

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

// Keep the response untouched: JSON export must include legacy and future fields.
export const integrityStatusLabels = {
  passed: '检查通过',
  warning: '存在警告',
  failed: '检查失败',
  incomplete: '检查未完成',
  error: '检查异常',
  skipped: '检查已跳过',
  unsupported: '检查不支持',
};

export function getIntegrityView(report) {
  const checks = Array.isArray(report?.checks) ? report.checks : [];
  const legacy = !Array.isArray(report?.checks);
  const status = ['passed', 'warning', 'failed', 'incomplete'].includes(
    report?.status,
  )
    ? report.status
    : legacy && typeof report?.healthy === 'boolean'
      ? !report.healthy
        ? 'failed'
        : report.warnings?.length
          ? 'warning'
          : 'passed'
      : 'incomplete';
  const summary = Object.fromEntries(
    ['passed', 'error', 'warning', 'skipped', 'unsupported'].map((key) => [
      key,
      typeof report?.summary?.[key] === 'number'
        ? report.summary[key]
        : legacy
          ? null
          : checks.filter((check) => check.status === key).length,
    ]),
  );
  return { checks, legacy, status, summary };
}

export function formatIntegrityValue(value) {
  if (value === undefined || value === null || value === '') return '—';
  return typeof value === 'object' ? JSON.stringify(value) : String(value);
}

export function integrityReportFilename(report) {
  const id = String(report.run_id || report.checked_at || 'legacy').replace(
    /[^a-zA-Z0-9_-]/g,
    '_',
  );
  return `database-integrity-${id}.json`;
}
