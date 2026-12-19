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

import React, { useCallback, useEffect, useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card, Empty, Skeleton, Tooltip, Typography } from '@douyinfe/semi-ui';
import { IconChevronDown, IconChevronRight } from '@douyinfe/semi-icons';
import {
  IllustrationNoResult,
  IllustrationNoResultDark,
} from '@douyinfe/semi-illustrations';
import { API, showError } from '../../helpers';
import { getModelGroupIcon } from '../../components/common/ModelGroupIcon';
import CardPro from '../../components/common/ui/CardPro';
import './index.css';

const { Text } = Typography;

// Three availability colors driven by the scheduling-score thresholds:
// green >= 70, orange 45-70, red < 45, gray means no traffic at all.
const STATUS_BAR_COLOR = {
  excellent: 'var(--semi-color-success)',
  good: 'var(--semi-color-success)',
  unstable: 'var(--semi-color-warning)',
  poor: 'var(--semi-color-danger)',
  unknown: 'var(--semi-color-fill-1)',
};

const STATUS_BAR_TEXT = {
  excellent: '可用',
  good: '可用',
  unstable: '不稳定',
  poor: '体验较差',
  unknown: '无调用',
};

const LEGEND_ITEMS = [
  { color: STATUS_BAR_COLOR.excellent, label: '可用' },
  { color: STATUS_BAR_COLOR.unstable, label: '不稳定' },
  { color: STATUS_BAR_COLOR.poor, label: '体验较差' },
  { color: STATUS_BAR_COLOR.unknown, label: '无调用' },
];

const padTimePart = (value) => String(value).padStart(2, '0');

const formatBucketTime = (timestamp) => {
  if (!timestamp) return '--';
  const date = new Date(timestamp * 1000);
  return `${padTimePart(date.getMonth() + 1)}-${padTimePart(date.getDate())} ${padTimePart(date.getHours())}:${padTimePart(date.getMinutes())}`;
};

const formatRefreshClock = (timestamp) => {
  if (!timestamp) {
    return '--:--';
  }
  const date = new Date(timestamp);
  return `${padTimePart(date.getHours())}:${padTimePart(date.getMinutes())}`;
};

const getBarStatus = (bucket) =>
  bucket?.has_data ? bucket.status || 'unknown' : 'unknown';

const formatTimeRange = (start, end) =>
  `${formatBucketTime(start)} – ${formatBucketTime(end)}`;

const AvailabilityStrip = ({ buckets, windowEnd, name, height = 20, t }) => {
  const [selectedStart, setSelectedStart] = useState(null);
  const slots = (buckets || []).map((bucket, index) => {
    const status = getBarStatus(bucket);
    const isInProgress = index === buckets.length - 1 && bucket.end > windowEnd;
    const range = formatTimeRange(
      bucket.start,
      isInProgress ? windowEnd : bucket.end,
    );
    const statusText = `${t(STATUS_BAR_TEXT[status])}${
      isInProgress ? ` · ${t('进行中')}` : ''
    }`;
    return {
      start: bucket.start,
      color: STATUS_BAR_COLOR[status],
      striped: isInProgress && bucket.has_data,
      range,
      statusText,
      label: `${range} · ${statusText}`,
    };
  });
  const selected = slots.find((slot) => slot.start === selectedStart);

  if (!slots.length) return null;
  return (
    <div className='model-monitor__strip min-w-0'>
      <div className='model-monitor__strip-scroll'>
        <div
          className='model-monitor__slots'
          role='group'
          aria-label={`${name} · ${t('时间范围')}`}
        >
          {slots.map((slot) => {
            const isSelected = slot.start === selectedStart;
            return (
              <Tooltip
                key={slot.start}
                showArrow
                content={
                  <div className='text-center tabular-nums'>
                    <div>{slot.range}</div>
                    <div>{slot.statusText}</div>
                  </div>
                }
              >
                <button
                  type='button'
                  className='model-monitor__slot'
                  aria-label={slot.label}
                  aria-pressed={isSelected}
                  onClick={() =>
                    setSelectedStart((prev) =>
                      prev === slot.start ? null : slot.start,
                    )
                  }
                >
                  <span
                    aria-hidden='true'
                    className={
                      isSelected
                        ? 'model-monitor__bar model-monitor__bar--selected'
                        : 'model-monitor__bar'
                    }
                    style={{
                      height,
                      backgroundColor: slot.color,
                      backgroundImage: slot.striped
                        ? 'repeating-linear-gradient(45deg, rgba(255, 255, 255, 0.25) 0 3px, transparent 3px 6px)'
                        : undefined,
                    }}
                  />
                </button>
              </Tooltip>
            );
          })}
        </div>
      </div>
      {selected && (
        <p className='m-0 mt-1 text-right text-xs tabular-nums text-semi-color-text-1'>
          {selected.label}
        </p>
      )}
    </div>
  );
};

const ModelRow = ({ model, windowEnd, t }) => {
  const modelIcon = getModelGroupIcon(model.model_name, 14);
  return (
    <div className='model-monitor__model-card'>
      <div className='flex min-w-0 items-center gap-1.5'>
        {modelIcon && <span className='flex shrink-0'>{modelIcon}</span>}
        <span className='font-mono text-[13px] leading-snug'>
          {model.model_name}
        </span>
      </div>
      <AvailabilityStrip
        name={model.model_name}
        buckets={model.buckets}
        windowEnd={windowEnd}
        height={15}
        t={t}
      />
    </div>
  );
};

const GroupBlock = ({ group, windowEnd, open, onToggle, t }) => {
  const modelsId = useId();
  const groupIcon = getModelGroupIcon(group.group, 15);
  const models = group.models || [];
  return (
    <div className='min-w-0 border-b border-semi-color-border last:border-b-0'>
      <div className='model-monitor__group-heading'>
        <button
          type='button'
          className='model-monitor__toggle'
          aria-expanded={open}
          aria-controls={modelsId}
          onClick={onToggle}
        >
          <span
            aria-hidden='true'
            className='flex shrink-0 text-semi-color-text-2'
          >
            {open ? (
              <IconChevronDown size='small' />
            ) : (
              <IconChevronRight size='small' />
            )}
          </span>
          {groupIcon && <span className='flex shrink-0'>{groupIcon}</span>}
          <Text strong className='min-w-0'>
            {group.group}
          </Text>
          {models.length > 0 && (
            <span className='model-monitor__count'>{models.length}</span>
          )}
        </button>
        <AvailabilityStrip
          name={group.group}
          buckets={group.buckets}
          windowEnd={windowEnd}
          height={20}
          t={t}
        />
      </div>
      <div id={modelsId} hidden={!open}>
        {open && (
          <div className='model-monitor__models'>
            {models.map((model) => (
              <ModelRow
                key={model.model_name}
                model={model}
                windowEnd={windowEnd}
                t={t}
              />
            ))}
          </div>
        )}
      </div>
    </div>
  );
};

const ModelMonitor = () => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [availability, setAvailability] = useState(null);
  const [expandedGroups, setExpandedGroups] = useState(() => new Set());
  const [nextRefreshAt, setNextRefreshAt] = useState(0);

  const fetchMonitor = useCallback(
    async (silent = false) => {
      if (!silent) {
        setLoading(true);
      }
      try {
        const res = await API.get('/api/model_monitor/availability');
        const { success, message, data } = res.data;
        if (!success) {
          showError(message);
          return;
        }
        setAvailability(data);
        setNextRefreshAt(Date.now() + (data?.refresh_seconds || 60) * 1000);
      } catch (error) {
        showError(t('加载失败'));
      } finally {
        if (!silent) {
          setLoading(false);
        }
      }
    },
    [t],
  );

  useEffect(() => {
    fetchMonitor();
    const timer = setInterval(() => fetchMonitor(true), 60 * 1000);
    return () => clearInterval(timer);
  }, [fetchMonitor]);

  const toggleGroup = (name) => {
    const key = String(name);
    setExpandedGroups((prev) => {
      const next = new Set(prev);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  };

  const windowEnd = availability?.window_end || 0;
  const headerArea = availability && (
    <div className='flex min-w-0 flex-col gap-2'>
      <div className='flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1'>
        <div className='min-w-0 flex-[1_1_18rem]'>
          <Text strong>{t('模型监控')}</Text>
          <div>
            <Text type='secondary' size='small'>
              {t('滚动24小时分组可用性，每2小时一个时段，按智能调度算法计算。')}
            </Text>
          </div>
        </div>
        <Text type='secondary' size='small' className='min-w-0'>
          {t('每1分钟动态更新数据')} · {t('下次更新时间:')}{' '}
          {formatRefreshClock(nextRefreshAt)}
        </Text>
      </div>
      <Text type='secondary' size='small' className='tabular-nums'>
        {t('时间范围')}: {formatTimeRange(availability.window_start, windowEnd)}
      </Text>
      <div className='flex flex-wrap items-center gap-x-4 gap-y-1.5'>
        {LEGEND_ITEMS.map((item) => (
          <span key={item.label} className='flex items-center gap-1.5'>
            <span
              className='inline-block h-2.5 w-2.5 shrink-0 rounded-[3px]'
              style={{ backgroundColor: item.color }}
            />
            <Text type='tertiary' size='small'>
              {t(item.label)}
            </Text>
          </span>
        ))}
      </div>
    </div>
  );

  if (loading) {
    return (
      <div className='model-monitor'>
        <Card className='model-monitor__placeholder !rounded-2xl'>
          <Skeleton active placeholder={<Skeleton.Paragraph rows={8} />} />
        </Card>
      </div>
    );
  }

  if (
    !availability ||
    !availability.groups ||
    availability.groups.length === 0
  ) {
    return (
      <div className='model-monitor'>
        <Card className='model-monitor__placeholder !rounded-2xl'>
          <Empty
            image={
              <IllustrationNoResult className='model-monitor__illustration' />
            }
            darkModeImage={
              <IllustrationNoResultDark className='model-monitor__illustration' />
            }
            description={t('暂无模型监控数据')}
          />
        </Card>
      </div>
    );
  }

  return (
    <div className='model-monitor'>
      <CardPro type='type2' t={t}>
        <div className='flex min-w-0 flex-col'>
          <div className='min-w-0 border-b border-semi-color-border pb-3'>
            {headerArea}
          </div>
          {availability.groups.map((group) => {
            const key = String(group.group);
            return (
              <GroupBlock
                key={key}
                group={group}
                windowEnd={windowEnd}
                open={expandedGroups.has(key)}
                onToggle={() => toggleGroup(key)}
                t={t}
              />
            );
          })}
        </div>
      </CardPro>
    </div>
  );
};

export default ModelMonitor;
