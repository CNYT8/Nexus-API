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

import React from 'react';
import { Button, Tag, Space, Skeleton } from '@douyinfe/semi-ui';
import { IconSearch } from '@douyinfe/semi-icons';
import { renderQuota } from '../../../helpers';
import CompactModeToggle from '../../common/ui/CompactModeToggle';
import LogExportActions from './LogExportActions';
import { useMinimumLoadingTime } from '../../../hooks/common/useMinimumLoadingTime';

const LogsActions = ({
  stat,
  loadingStat,
  showStat,
  compactMode,
  setCompactMode,
  getFormValues,
  isAdminUser,
  compactHeader,
  filtersId,
  filterButtonId,
  filtersOpen,
  toggleFilters,
  t,
}) => {
  const showSkeleton = useMinimumLoadingTime(loadingStat);
  const needSkeleton = !showStat || showSkeleton;

  const placeholder = (
    <Space wrap={compactHeader}>
      <Skeleton.Title style={{ width: 108, height: 21, borderRadius: 6 }} />
      <Skeleton.Title style={{ width: 65, height: 21, borderRadius: 6 }} />
      <Skeleton.Title style={{ width: 64, height: 21, borderRadius: 6 }} />
    </Space>
  );

  const stats = (
    <Skeleton loading={needSkeleton} active placeholder={placeholder}>
      <Space wrap={compactHeader}>
        <Tag
          color='blue'
          style={{
            fontWeight: 500,
            boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
            padding: 13,
          }}
          className='!rounded-lg'
        >
          {t('消耗额度')}: {renderQuota(stat.quota)}
        </Tag>
        <Tag
          color='pink'
          style={{
            fontWeight: 500,
            boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
            padding: 13,
          }}
          className='!rounded-lg'
        >
          RPM: {stat.rpm}
        </Tag>
        <Tag
          color='white'
          style={{
            border: 'none',
            boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
            fontWeight: 500,
            padding: 13,
          }}
          className='!rounded-lg'
        >
          TPM: {stat.tpm}
        </Tag>
      </Space>
    </Skeleton>
  );
  const tableMode = (
    <CompactModeToggle
      compactMode={compactMode}
      setCompactMode={setCompactMode}
      t={t}
    />
  );

  return (
    <div
      className={
        compactHeader
          ? 'flex w-full flex-wrap items-start gap-2'
          : 'flex flex-col md:flex-row justify-between items-start md:items-center gap-2 w-full'
      }
    >
      {!compactHeader && stats}
      {compactHeader && (
        <Button
          type='tertiary'
          size='small'
          id={filterButtonId}
          icon={<IconSearch />}
          aria-controls={filtersId}
          aria-expanded={filtersOpen}
          onClick={toggleFilters}
        >
          {t('筛选')}
        </Button>
      )}
      <Space wrap={!compactHeader} align={compactHeader ? 'start' : 'center'}>
        <LogExportActions
          getFormValues={getFormValues}
          isAdminUser={isAdminUser}
          compactHeader={compactHeader}
          compactDetails={
            <div className='flex flex-col gap-2'>
              <span className='font-medium'>{t('使用统计')}</span>
              {stats}
              {tableMode}
            </div>
          }
        />
        {!compactHeader && tableMode}
      </Space>
    </div>
  );
};

export default LogsActions;
