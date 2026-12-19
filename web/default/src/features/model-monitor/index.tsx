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
import { useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Activity, ChevronDown, ChevronRight, Database } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { getModelGroupIcon } from '@/lib/model-group-icon'
import { cn } from '@/lib/utils'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { EmptyState } from '@/components/empty-state'
import { SectionPageLayout } from '@/components/layout'
import { getModelMonitorAvailability } from './api'
import type {
  ModelMonitorAvailabilityBucket,
  ModelMonitorAvailabilityGroup,
  ModelMonitorAvailabilityModel,
  ModelMonitorStatus,
} from './types'

// Three availability colors driven by the scheduling-score thresholds:
// green >= 70, orange 45-70, red < 45, gray means no traffic at all.
const barClassName: Record<ModelMonitorStatus, string> = {
  excellent: 'bg-emerald-500 dark:bg-emerald-500',
  good: 'bg-emerald-500 dark:bg-emerald-500',
  unstable: 'bg-amber-500 dark:bg-amber-500',
  poor: 'bg-red-600 dark:bg-red-500',
  unknown: 'bg-muted-foreground/30 dark:bg-muted-foreground/30',
}

const barTextKey: Record<ModelMonitorStatus, string> = {
  excellent: 'Available',
  good: 'Available',
  unstable: 'Unstable',
  poor: 'Poor',
  unknown: 'No calls',
}

const legendItems: { className: string; key: string }[] = [
  { className: 'bg-emerald-500', key: 'Available' },
  { className: 'bg-amber-500', key: 'Unstable' },
  { className: 'bg-red-600', key: 'Poor' },
  { className: 'bg-muted-foreground/30', key: 'No calls' },
]

const inProgressStripe =
  'repeating-linear-gradient(45deg, rgba(255,255,255,0.25) 0 3px, transparent 3px 6px)'

function padTimePart(value: number): string {
  return String(value).padStart(2, '0')
}

function formatBucketTime(timestamp: number): string {
  if (!timestamp) return '--'
  const date = new Date(timestamp * 1000)
  return `${padTimePart(date.getMonth() + 1)}-${padTimePart(date.getDate())} ${padTimePart(date.getHours())}:${padTimePart(date.getMinutes())}`
}

function formatRefreshClock(timestamp: number): string {
  if (!timestamp) return '--:--'
  const date = new Date(timestamp)
  return `${padTimePart(date.getHours())}:${padTimePart(date.getMinutes())}`
}

function getBarStatus(
  bucket: ModelMonitorAvailabilityBucket
): ModelMonitorStatus {
  return bucket.has_data ? bucket.status || 'unknown' : 'unknown'
}

function AvailabilityStrip({
  buckets,
  windowEnd,
  label,
  height = 22,
}: {
  buckets: ModelMonitorAvailabilityBucket[]
  windowEnd: number
  label: string
  height?: number
}) {
  const { t } = useTranslation()
  // Keep the selected time (not its index) as the 24-hour window rolls forward.
  const [selectedStart, setSelectedStart] = useState<number | null>(null)
  const segments = buckets.map((bucket, index) => {
    const status = getBarStatus(bucket)
    const inProgress = index === buckets.length - 1 && bucket.end > windowEnd
    const end = formatBucketTime(inProgress ? windowEnd : bucket.end)
    const rangeText = `${formatBucketTime(bucket.start)} – ${end}`
    const statusText = `${t(barTextKey[status])}${
      inProgress ? ` · ${t('In progress')}` : ''
    }`
    const text = `${rangeText} · ${statusText}`
    return { bucket, status, inProgress, rangeText, statusText, text }
  })
  const selected = segments.find(({ bucket }) => bucket.start === selectedStart)
  if (segments.length === 0) return null

  return (
    <div className='min-w-0'>
      <div
        role='group'
        aria-label={`${label} · ${t('Time range')}`}
        className='overflow-x-auto overscroll-x-contain'
      >
        {/* Align right when space permits; keep first segment reachable at scrollLeft=0. */}
        <div className='flex w-full min-w-min items-center justify-end gap-[3px]'>
          {segments.map(
            ({ bucket, status, inProgress, rangeText, statusText, text }) => {
              const isSelected = bucket.start === selectedStart
              return (
                <Tooltip key={bucket.start}>
                  <TooltipTrigger
                    render={
                      <button
                        type='button'
                        aria-label={text}
                        aria-pressed={isSelected}
                        onClick={() =>
                          setSelectedStart((prev) =>
                            prev === bucket.start ? null : bucket.start
                          )
                        }
                        className='focus-visible:ring-ring/50 flex h-7 w-4 shrink-0 items-center justify-center rounded-[4px] bg-transparent p-0 outline-none focus-visible:ring-2 any-pointer-coarse:h-9 any-pointer-coarse:w-5'
                      />
                    }
                  >
                    <span
                      aria-hidden='true'
                      className={cn(
                        'w-2.5 rounded-[3px] transition-opacity hover:opacity-85',
                        isSelected && 'ring-foreground/60 ring-1 ring-offset-1',
                        barClassName[status]
                      )}
                      style={{
                        height,
                        backgroundImage:
                          inProgress && bucket.has_data
                            ? inProgressStripe
                            : undefined,
                      }}
                    />
                  </TooltipTrigger>
                  <TooltipContent>
                    <div className='text-center tabular-nums'>
                      <div>{rangeText}</div>
                      <div>{statusText}</div>
                    </div>
                  </TooltipContent>
                </Tooltip>
              )
            }
          )}
        </div>
      </div>
      {selected && (
        <p className='text-muted-foreground mt-1 text-end text-xs wrap-anywhere tabular-nums'>
          {selected.text}
        </p>
      )}
    </div>
  )
}

function ModelRow(props: {
  model: ModelMonitorAvailabilityModel
  windowEnd: number
}) {
  const modelIcon = getModelGroupIcon(props.model.model_name, 14)
  return (
    <div className='border-border/80 bg-muted/20 flex min-w-0 flex-col gap-1.5 rounded-lg border px-3 py-2.5'>
      <div className='flex min-w-0 items-center gap-1.5'>
        {modelIcon && <span className='flex shrink-0'>{modelIcon}</span>}
        <span className='font-mono text-[13px] leading-snug wrap-anywhere'>
          {props.model.model_name}
        </span>
      </div>
      <AvailabilityStrip
        label={props.model.model_name}
        buckets={props.model.buckets}
        windowEnd={props.windowEnd}
        height={15}
      />
    </div>
  )
}

function GroupBlock(props: {
  group: ModelMonitorAvailabilityGroup
  windowEnd: number
  open: boolean
  onToggle: () => void
}) {
  const { t } = useTranslation()
  const modelsId = useId()
  const groupIcon = getModelGroupIcon(props.group.group, 15)
  const modelCount = props.group.models.length
  return (
    <div className='border-border min-w-0 border-b last:border-b-0'>
      <div className='grid grid-cols-1 items-center gap-x-4 gap-y-1.5 py-2.5 @2xl/monitor:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]'>
        <button
          type='button'
          aria-expanded={props.open}
          aria-controls={modelsId}
          className='text-foreground/90 hover:bg-muted/50 hover:text-foreground focus-visible:ring-ring/50 -ms-1.5 flex min-h-9 min-w-0 items-center gap-2 rounded-md px-1.5 py-1 text-start transition-colors outline-none focus-visible:ring-2 any-pointer-coarse:min-h-[44px]'
          onClick={props.onToggle}
        >
          {props.open ? (
            <ChevronDown
              aria-hidden='true'
              className='text-muted-foreground size-4 shrink-0'
            />
          ) : (
            <ChevronRight
              aria-hidden='true'
              className='text-muted-foreground size-4 shrink-0'
            />
          )}
          {groupIcon && <span className='flex shrink-0'>{groupIcon}</span>}
          <span className='font-semibold wrap-anywhere'>
            {props.group.group}
          </span>
          {modelCount > 0 && (
            <span className='bg-muted text-muted-foreground shrink-0 rounded-full px-1.5 py-0.5 text-[11px] leading-none font-medium tabular-nums'>
              {modelCount}
            </span>
          )}
        </button>
        <AvailabilityStrip
          label={props.group.group}
          buckets={props.group.buckets}
          windowEnd={props.windowEnd}
          height={20}
        />
      </div>
      <div id={modelsId} hidden={!props.open}>
        {props.open && (
          <div className='grid grid-cols-1 gap-2 pt-0.5 pb-3.5 @2xl/monitor:ps-6 @3xl/monitor:grid-cols-2'>
            {props.group.models.map((model) => (
              <ModelRow
                key={model.model_name}
                model={model}
                windowEnd={props.windowEnd}
              />
            ))}
            {modelCount === 0 && (
              <span className='text-muted-foreground px-1 py-2 text-sm'>
                {t('No models in this group')}
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

function LoadingSkeleton() {
  return (
    <div className='space-y-3'>
      <Card>
        <CardHeader className='grid-cols-1'>
          <Skeleton className='h-5 w-40 max-w-full' />
          <Skeleton className='h-4 w-72 max-w-full' />
        </CardHeader>
      </Card>
      {Array.from({ length: 4 }).map((_, index) => (
        <Card key={index}>
          <CardContent className='space-y-4 pt-0'>
            <div className='flex items-center gap-3'>
              <Skeleton className='size-4' />
              <Skeleton className='h-4 w-24' />
              <Skeleton className='h-6 flex-1' />
            </div>
          </CardContent>
        </Card>
      ))}
    </div>
  )
}

export function ModelMonitor() {
  const { t } = useTranslation()
  const monitorQuery = useQuery({
    queryKey: ['model-monitor-availability'],
    queryFn: getModelMonitorAvailability,
    staleTime: 60 * 1000,
    refetchInterval: 60 * 1000,
  })

  const availability = monitorQuery.data?.data
  const windowEnd = availability?.window_end ?? 0
  const [expandedGroups, setExpandedGroups] = useState(() => new Set<string>())
  const nextRefreshAt = monitorQuery.dataUpdatedAt
    ? monitorQuery.dataUpdatedAt + (availability?.refresh_seconds || 60) * 1000
    : 0

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Model Monitor')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        {monitorQuery.isLoading ? (
          <LoadingSkeleton />
        ) : !availability || availability.groups.length === 0 ? (
          <EmptyState
            icon={Database}
            title={t('No model monitor data')}
            description={t('Model scores will appear after recent requests.')}
            bordered
          />
        ) : (
          <div className='min-w-0 space-y-3 sm:space-y-4'>
            <Card className='hover:translate-y-0 hover:shadow-none'>
              <CardHeader className='grid-cols-1 px-3 sm:px-4'>
                <CardTitle className='flex items-center gap-2 wrap-anywhere'>
                  <Activity className='text-muted-foreground size-4 shrink-0' />
                  {t('Group availability')}
                </CardTitle>
                <CardDescription className='wrap-anywhere'>
                  {t(
                    'Rolling 24-hour group availability in 2-hour segments, scored by the scheduling algorithm.'
                  )}
                </CardDescription>
                <p className='text-muted-foreground text-xs wrap-anywhere tabular-nums'>
                  {t('Time range')}:{' '}
                  {formatBucketTime(availability.window_start)}
                  {' – '}
                  {formatBucketTime(windowEnd)}
                </p>
              </CardHeader>
              <CardContent className='flex flex-wrap items-center gap-x-4 gap-y-1.5 px-3 sm:px-4'>
                {legendItems.map((item) => (
                  <span key={item.key} className='flex items-center gap-1.5'>
                    <span
                      className={cn(
                        'inline-block h-2.5 w-2.5 shrink-0 rounded-[3px]',
                        item.className
                      )}
                    />
                    <span className='text-muted-foreground text-xs'>
                      {t(item.key)}
                    </span>
                  </span>
                ))}
                <span className='text-muted-foreground w-full text-xs wrap-anywhere sm:ms-auto sm:w-auto'>
                  {t('每1分钟动态更新数据')} · {t('下次更新时间:')}{' '}
                  {formatRefreshClock(nextRefreshAt)}
                </span>
              </CardContent>
            </Card>

            <Card className='hover:translate-y-0 hover:shadow-none'>
              <CardContent className='@container/monitor min-w-0 px-3 sm:px-4'>
                {availability.groups.map((group) => {
                  const key = String(group.group)
                  return (
                    <GroupBlock
                      key={key}
                      group={group}
                      windowEnd={windowEnd}
                      open={expandedGroups.has(key)}
                      onToggle={() =>
                        setExpandedGroups((prev) => {
                          const next = new Set(prev)
                          if (next.has(key)) {
                            next.delete(key)
                          } else {
                            next.add(key)
                          }
                          return next
                        })
                      }
                    />
                  )
                })}
              </CardContent>
            </Card>
          </div>
        )}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
