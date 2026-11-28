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

import React, { useState } from 'react';
import { Button, Modal, Tag } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { downloadTextAsFile, showError, timestamp2string } from '../../helpers';
import {
  formatIntegrityValue,
  getIntegrityView,
  integrityReportFilename,
  integrityStatusLabels,
} from '../../helpers/databaseIntegrity';

const statusColors = {
  passed: 'green',
  warning: 'orange',
  failed: 'red',
  error: 'red',
  incomplete: 'grey',
  skipped: 'grey',
  unsupported: 'grey',
};

export default function DatabaseIntegrityReport({ report, visible, onClose }) {
  const { t } = useTranslation();
  const [pagination, setPagination] = useState({ report: null, page: 1 });
  if (!report) return null;
  const { checks, legacy, status, summary } = getIntegrityView(report);
  const pageSize = 20;
  const pageCount = Math.max(1, Math.ceil(checks.length / pageSize));
  const page =
    pagination.report === report ? Math.min(pagination.page, pageCount) : 1;
  const changePage = (nextPage) => setPagination({ report, page: nextPage });
  const visibleChecks = checks.slice((page - 1) * pageSize, page * pageSize);
  const value = formatIntegrityValue;
  const time = (seconds) =>
    typeof seconds === 'number' && seconds > 0
      ? timestamp2string(seconds)
      : '—';
  const statusLabel = (code) =>
    integrityStatusLabels[code]
      ? t(integrityStatusLabels[code])
      : `${t('未知状态')} (${value(code)})`;
  const overview = [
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
  ];
  const exportReport = () => {
    try {
      downloadTextAsFile(
        JSON.stringify(report, null, 2),
        integrityReportFilename(report),
      );
    } catch {
      showError(t('报告导出失败'));
    }
  };
  const logBlocks = [
    [t('异常详情'), report.issues],
    [t('警告与兼容性提示'), report.warnings],
    [t('检测日志'), report.logs],
  ];

  return (
    <Modal
      title={t('数据库完整性检查报告')}
      visible={visible}
      onCancel={onClose}
      width={900}
      style={{ maxWidth: 'calc(100vw - 24px)' }}
      bodyStyle={{ maxHeight: '70vh', overflowY: 'auto', overflowX: 'hidden' }}
      footer={
        <div className='flex flex-wrap justify-end gap-2'>
          <Button onClick={exportReport}>{t('导出报告 JSON')}</Button>
          <Button type='primary' onClick={onClose}>
            {t('关闭')}
          </Button>
        </div>
      }
    >
      <div
        className='flex min-w-0 flex-col gap-4'
        style={{ overflowWrap: 'anywhere' }}
      >
        <div>
          <Tag color={statusColors[status]}>{statusLabel(status)}</Tag>
        </div>
        <p>{t('仅反映本次已执行的检查，不代表所有数据或功能均已验证。')}</p>
        {legacy && <p>{t('旧版报告未提供逐项检查和完整统计。')}</p>}
        {report.truncated && (
          <p style={{ color: 'var(--semi-color-warning)' }}>
            {t('报告内容已截断，请结合服务器日志排查。')}
          </p>
        )}
        <dl className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          {overview.map(([label, content]) => (
            <div key={label} className='min-w-0'>
              <dt style={{ color: 'var(--semi-color-text-2)' }}>{label}</dt>
              <dd className='m-0'>{value(content)}</dd>
            </div>
          ))}
        </dl>
        <section>
          <h4>{t('检查汇总')}</h4>
          <div className='flex flex-wrap gap-2'>
            {Object.entries(summary).map(([code, count]) => (
              <Tag key={code} color={statusColors[code]}>
                {statusLabel(code)}: {value(count)}
              </Tag>
            ))}
          </div>
        </section>
        <section className='min-w-0 space-y-3'>
          <h4>
            {t('逐项检查')} ({checks.length})
          </h4>
          {pageCount > 1 && (
            <div className='flex flex-wrap items-center gap-2'>
              <Button disabled={page <= 1} onClick={() => changePage(page - 1)}>
                {t('上一页')}
              </Button>
              <span>
                {page} / {pageCount}
              </span>
              <Button
                disabled={page >= pageCount}
                onClick={() => changePage(page + 1)}
              >
                {t('下一页')}
              </Button>
            </div>
          )}
          {checks.length === 0 && <p>{t('未返回逐项检查。')}</p>}
          {visibleChecks.map((check, index) => (
            <article key={index} className='min-w-0 rounded-lg border p-3'>
              <div className='mb-2 flex flex-wrap items-center gap-2'>
                <strong>{value(check.check)}</strong>
                <Tag color={statusColors[check.status] || 'grey'}>
                  {statusLabel(check.status)}
                </Tag>
              </div>
              <dl className='grid grid-cols-1 gap-2 sm:grid-cols-2'>
                {[
                  [t('数据库'), check.database],
                  [t('数据表'), check.table],
                  [t('对象'), check.object],
                  [t('预期值'), check.expected],
                  [t('实际值'), check.actual],
                  [t('异常数量'), check.count],
                  [t('已检查行数'), check.rows_checked],
                  [t('检查信息'), check.message],
                ]
                  .filter(
                    ([, content]) =>
                      content !== undefined &&
                      content !== null &&
                      content !== '',
                  )
                  .map(([label, content]) => (
                    <div key={label} className='min-w-0'>
                      <dt style={{ color: 'var(--semi-color-text-2)' }}>
                        {label}
                      </dt>
                      <dd className='m-0 whitespace-pre-wrap'>
                        {value(content)}
                      </dd>
                    </div>
                  ))}
              </dl>
            </article>
          ))}
        </section>
        {(summary.warning > 0 || report.warnings?.length > 0) && (
          <p>{t('警告可能涉及兼容性或其他风险，请逐项核实。')}</p>
        )}
        {logBlocks.map(([label, lines]) => (
          <section key={label} className='min-w-0'>
            <h4>{label}</h4>
            <pre
              className='m-0 max-h-64 overflow-auto whitespace-pre-wrap rounded-lg p-3 text-xs'
              style={{
                backgroundColor: 'var(--semi-color-fill-0)',
                overflowWrap: 'anywhere',
              }}
            >
              {Array.isArray(lines) && lines.length > 0
                ? lines.join('\n')
                : '—'}
            </pre>
          </section>
        ))}
      </div>
    </Modal>
  );
}
