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

import React, { useId, useState, useSyncExternalStore } from 'react';
import CardPro from '../../common/ui/CardPro';
import LogsTable from './UsageLogsTable';
import LogsActions from './UsageLogsActions';
import LogsFilters from './UsageLogsFilters';
import ColumnSelectorModal from './modals/ColumnSelectorModal';
import UserInfoModal from './modals/UserInfoModal';
import ChannelAffinityUsageCacheModal from './modals/ChannelAffinityUsageCacheModal';
import ParamOverrideModal from './modals/ParamOverrideModal';
import { useLogsData } from '../../../hooks/usage-logs/useUsageLogsData';
import { useIsMobile } from '../../../hooks/common/useIsMobile';
import { createCardProPagination } from '../../../helpers/utils';

const shortLandscapeQuery = '(orientation: landscape) and (max-height: 600px)';
const subscribeToShortLandscape = (callback) => {
  const media = window.matchMedia(shortLandscapeQuery);
  media.addEventListener('change', callback);
  return () => media.removeEventListener('change', callback);
};
const isShortLandscape = () => window.matchMedia(shortLandscapeQuery).matches;

const LogsPage = () => {
  const logsData = useLogsData();
  const isMobile = useIsMobile();
  const compactHeader = useSyncExternalStore(
    subscribeToShortLandscape,
    isShortLandscape,
    () => false,
  );
  const [filtersOpen, setFiltersOpen] = useState(false);
  const filtersId = useId();
  const filterButtonId = `${filtersId}-toggle`;

  const submitFilters = () => {
    if (compactHeader) {
      document.getElementById(filterButtonId)?.focus();
      setFiltersOpen(false);
    }
    return logsData.refresh();
  };

  return (
    <>
      {/* Modals */}
      <ColumnSelectorModal {...logsData} />
      <UserInfoModal {...logsData} />
      <ChannelAffinityUsageCacheModal {...logsData} />
      <ParamOverrideModal {...logsData} />

      {/* Main Content */}
      <CardPro
        type='type2'
        className={compactHeader ? '[&_.semi-card-header]:!py-1.5' : undefined}
        compactHeader={compactHeader}
        statsArea={
          <LogsActions
            {...logsData}
            compactHeader={compactHeader}
            filtersId={filtersId}
            filterButtonId={filterButtonId}
            filtersOpen={filtersOpen}
            toggleFilters={() => setFiltersOpen((open) => !open)}
          />
        }
        searchArea={
          <div
            id={filtersId}
            className={
              compactHeader
                ? 'max-h-[45dvh] overflow-y-auto overscroll-contain'
                : undefined
            }
            hidden={compactHeader && !filtersOpen}
          >
            <LogsFilters
              {...logsData}
              compactHeader={compactHeader}
              onSearch={submitFilters}
            />
          </div>
        }
        paginationArea={createCardProPagination({
          currentPage: logsData.activePage,
          pageSize: logsData.pageSize,
          total: logsData.logCount,
          onPageChange: logsData.handlePageChange,
          onPageSizeChange: logsData.handlePageSizeChange,
          isMobile: isMobile,
          t: logsData.t,
        })}
        t={logsData.t}
      >
        <LogsTable {...logsData} />
      </CardPro>
    </>
  );
};

export default LogsPage;
