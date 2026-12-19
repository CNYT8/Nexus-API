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

import React, { useEffect, useMemo, useRef } from 'react';
import { Empty } from '@douyinfe/semi-ui';
import CardTable from '../../common/ui/CardTable';
import {
  IllustrationNoResult,
  IllustrationNoResultDark,
} from '@douyinfe/semi-illustrations';
import { getLogsColumns } from './UsageLogsColumnDefs';
import ResponseModelObservation from './ResponseModelObservation';
import './usage-log-details.css';

const LogsTable = (logsData) => {
  const {
    logs,
    expandData,
    loading,
    activePage,
    pageSize,
    logCount,
    compactMode,
    visibleColumns,
    handlePageChange,
    handlePageSizeChange,
    copyText,
    showUserInfoFunc,
    openChannelAffinityUsageCacheModal,
    hasExpandableRows,
    isAdminUser,
    billingDisplayMode,
    t,
    COLUMN_KEYS,
  } = logsData;

  // Get all columns
  const allColumns = useMemo(() => {
    return getLogsColumns({
      t,
      COLUMN_KEYS,
      copyText,
      showUserInfoFunc,
      openChannelAffinityUsageCacheModal,
      isAdminUser,
      billingDisplayMode,
    }).map((column) => {
      if (!isAdminUser || column.key !== COLUMN_KEYS.MODEL) return column;
      return {
        ...column,
        render: (text, record, index) => (
          <div
            style={{
              display: 'flex',
              flexWrap: 'wrap',
              alignItems: 'center',
              gap: 6,
            }}
          >
            {column.render(text, record, index)}
            <ResponseModelObservation
              other={record.other}
              isAdmin={isAdminUser}
              t={t}
            />
          </div>
        ),
      };
    });
  }, [
    t,
    COLUMN_KEYS,
    copyText,
    showUserInfoFunc,
    openChannelAffinityUsageCacheModal,
    isAdminUser,
    billingDisplayMode,
  ]);

  // Filter columns based on visibility settings
  const getVisibleColumns = () => {
    return allColumns.filter(
      (column) =>
        column.key === COLUMN_KEYS.CLIENT || visibleColumns[column.key],
    );
  };

  const visibleColumnsList = useMemo(() => {
    return getVisibleColumns();
  }, [visibleColumns, allColumns]);

  const tableColumns = useMemo(() => {
    return compactMode
      ? visibleColumnsList.map(({ fixed, ...rest }) => rest)
      : visibleColumnsList;
  }, [compactMode, visibleColumnsList]);

  const tableRegionRef = useRef(null);

  useEffect(() => {
    if (window.CSS?.supports?.('width', '1cqw')) return undefined;

    const region = tableRegionRef.current;
    if (!region || typeof ResizeObserver === 'undefined') return undefined;

    const updateDetailWidth = () => {
      const tableBody = region.querySelector('.semi-table-body');
      const width = tableBody?.clientWidth || region.clientWidth;
      if (width > 0) {
        region.style.setProperty('--usage-logs-detail-width', `${width}px`);
      }
    };

    updateDetailWidth();
    const observer = new ResizeObserver(updateDetailWidth);
    observer.observe(region);

    return () => observer.disconnect();
  }, []);

  const expandRowRender = (record) => {
    const details = expandData[record.key] || [];
    const fullWidthLabels = new Set([
      t('日志详情'),
      t('其他详情'),
      t('流错误详情'),
      t('审计信息'),
      t('订阅说明'),
      t('操作参数'),
      t('拦截原因'),
      t('Request ID'),
      t('请求路径'),
      t('计费过程'),
    ]);

    return (
      <dl className='usage-log-details-grid'>
        {details.map(({ key, value }, itemIndex) => {
          const isFullWidth =
            fullWidthLabels.has(key) || React.isValidElement(value);
          const itemClassName = isFullWidth
            ? 'usage-log-detail-item usage-log-detail-item--wide'
            : 'usage-log-detail-item';
          return (
            <div key={`${String(key)}-${itemIndex}`} className={itemClassName}>
              <dt className='usage-log-detail-label'>{key}</dt>
              <dd className='usage-log-detail-value'>{value}</dd>
            </div>
          );
        })}
      </dl>
    );
  };

  return (
    <div ref={tableRegionRef} className='usage-logs-table-region'>
      <CardTable
        columns={tableColumns}
        {...(hasExpandableRows() && {
          expandedRowRender: expandRowRender,
          expandRowByClick: true,
          rowExpandable: (record) =>
            expandData[record.key] && expandData[record.key].length > 0,
        })}
        dataSource={logs}
        rowKey='key'
        loading={loading}
        scroll={compactMode ? undefined : { x: 'max-content' }}
        className='usage-logs-semi-table rounded-xl overflow-hidden'
        size='small'
        empty={
          <Empty
            image={<IllustrationNoResult style={{ width: 150, height: 150 }} />}
            darkModeImage={
              <IllustrationNoResultDark style={{ width: 150, height: 150 }} />
            }
            description={t('搜索无结果')}
            style={{ padding: 30 }}
          />
        }
        pagination={{
          currentPage: activePage,
          pageSize: pageSize,
          total: logCount,
          pageSizeOptions: [10, 20, 50, 100],
          showSizeChanger: true,
          onPageSizeChange: (size) => {
            handlePageSizeChange(size);
          },
          onPageChange: handlePageChange,
        }}
        hidePagination={true}
      />
    </div>
  );
};

export default LogsTable;
