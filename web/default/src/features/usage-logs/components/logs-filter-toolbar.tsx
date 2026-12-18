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
import { useState, type ComponentProps, type ReactNode } from 'react'
import { type Table } from '@tanstack/react-table'
import { ChevronDown, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { useMediaQuery } from '@/hooks'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
  DrawerTrigger,
} from '@/components/ui/drawer'
import { Input } from '@/components/ui/input'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { DataTableViewOptions } from '@/components/data-table'

const SHORT_LANDSCAPE = '(orientation: landscape) and (max-height: 600px)'

interface FilterActions {
  hasActiveFilters: boolean
  searchLoading?: boolean
  onReset: () => void
  onSearch: () => void
}

interface LogsFilterToolbarProps<TData> extends FilterActions {
  table: Table<TData>
  primaryFilters: ReactNode
  advancedFilters?: ReactNode
  mobilePinnedFilters?: ReactNode
  mobileFilters?: ReactNode
  mobileFilterCount?: number
  compactOnLandscape?: boolean
  renderActions?: (compact: boolean) => ReactNode
  hasAdvancedActiveFilters?: boolean
  advancedFilterCount?: number
  className?: string
}

interface LogsFilterFieldProps {
  children: ReactNode
  wide?: boolean
  className?: string
}

export function LogsFilterField(props: LogsFilterFieldProps) {
  return (
    <div
      className={cn(
        'min-w-0 [&_[data-slot=select-trigger]]:w-full [&_[data-slot=select-trigger]]:text-sm [&_[data-slot=select-value]]:leading-5',
        props.wide && 'sm:col-span-2',
        props.className
      )}
    >
      {props.children}
    </div>
  )
}

export function LogsFilterInput(props: ComponentProps<typeof Input>) {
  return (
    <Input
      {...props}
      className={cn('h-8 min-w-0 text-sm leading-5', props.className)}
    />
  )
}

function SearchButton({
  searchLoading,
  type = 'button',
  onClick,
}: Pick<ComponentProps<typeof Button>, 'type' | 'onClick'> & {
  searchLoading?: boolean
}) {
  const { t } = useTranslation()
  return (
    <Button type={type} onClick={onClick} disabled={searchLoading}>
      {searchLoading && <Loader2 aria-hidden className='animate-spin' />}
      {t('Search')}
    </Button>
  )
}

function FilterButtons(props: FilterActions & { submit?: boolean }) {
  const { t } = useTranslation()
  return (
    <>
      <Button
        type='button'
        variant='outline'
        onClick={props.onReset}
        disabled={!props.hasActiveFilters}
      >
        {t('Reset')}
      </Button>
      <SearchButton
        type={props.submit ? 'submit' : 'button'}
        onClick={props.submit ? undefined : props.onSearch}
        searchLoading={props.searchLoading}
      />
    </>
  )
}

function LogFiltersOverlay({
  compact,
  filterCount,
  children,
  ...actions
}: FilterActions & {
  compact: boolean
  filterCount: number
  children: ReactNode
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const trigger = (
    <Button
      type='button'
      variant={compact ? 'outline' : 'ghost'}
      className={cn(
        'text-muted-foreground hover:text-foreground gap-1 px-2',
        filterCount > 0 && 'text-primary hover:text-primary'
      )}
    >
      {t('Filter')}
      {filterCount > 0 && (
        <Badge className='ml-0.5 size-5 justify-center p-0 text-[10px]'>
          {filterCount}
        </Badge>
      )}
    </Button>
  )
  const description = t('Adjust filters, then search to refresh the logs.')
  const handleReset = () => {
    actions.onReset()
    setOpen(false)
  }
  const handleSearch = () => {
    if (actions.searchLoading) return
    actions.onSearch()
    setOpen(false)
  }
  const buttons = (
    <FilterButtons
      {...actions}
      submit={compact}
      onReset={handleReset}
      onSearch={handleSearch}
    />
  )

  if (compact) {
    return (
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetTrigger render={trigger} />
        <SheetContent className='h-dvh w-[min(100%,30rem)] gap-0 sm:max-w-none'>
          <SheetHeader className='border-border/70 shrink-0 border-b py-2.5 pr-12'>
            <SheetTitle>{t('Filter')}</SheetTitle>
            <SheetDescription>{description}</SheetDescription>
          </SheetHeader>
          <form
            className='flex min-h-0 flex-1 flex-col'
            onSubmit={(event) => {
              event.preventDefault()
              handleSearch()
            }}
          >
            <div className='grid min-h-0 flex-1 content-start gap-2 overflow-y-auto overscroll-contain px-4 py-3 sm:grid-cols-2'>
              {children}
            </div>
            <SheetFooter className='border-border/70 grid shrink-0 grid-cols-2 border-t px-4 py-2.5'>
              {buttons}
            </SheetFooter>
          </form>
        </SheetContent>
      </Sheet>
    )
  }

  return (
    <Drawer open={open} onOpenChange={setOpen}>
      <DrawerTrigger asChild>{trigger}</DrawerTrigger>
      <DrawerContent className='max-h-[85dvh] p-0'>
        <div className='mx-auto flex w-full max-w-md flex-1 flex-col overflow-hidden'>
          <DrawerHeader className='border-border/70 border-b px-4 py-3 text-left'>
            <DrawerTitle>{t('Filter')}</DrawerTitle>
            <DrawerDescription>{description}</DrawerDescription>
          </DrawerHeader>
          <div className='flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto px-4 py-3'>
            {children}
          </div>
          <DrawerFooter className='border-border/70 grid grid-cols-2 gap-2 border-t px-4 py-3'>
            {buttons}
          </DrawerFooter>
        </div>
      </DrawerContent>
    </Drawer>
  )
}

export function LogsFilterToolbar<TData>(props: LogsFilterToolbarProps<TData>) {
  const { t } = useTranslation()
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const isMobile = useMediaQuery('(max-width: 640px)')
  const isShortLandscape = useMediaQuery(SHORT_LANDSCAPE)
  const compact = !!props.compactOnLandscape && isShortLandscape
  const mobile = !compact && isMobile && props.mobilePinnedFilters != null
  const overlay = compact || mobile
  const activeAdvancedCount =
    props.advancedFilterCount ?? (props.hasAdvancedActiveFilters ? 1 : 0)
  const activeFilterCount = props.mobileFilterCount ?? activeAdvancedCount
  const actions = {
    hasActiveFilters: props.hasActiveFilters,
    searchLoading: props.searchLoading,
    onReset: props.onReset,
    onSearch: props.onSearch,
  }

  return (
    <div
      className={cn(
        'bg-card/50 rounded-lg border',
        compact ? 'px-2 py-1.5' : mobile ? 'p-2.5' : 'p-2.5 sm:p-3',
        props.className
      )}
    >
      {mobile && <div className='grid gap-2'>{props.mobilePinnedFilters}</div>}
      {!overlay && (
        <>
          <div className='flex flex-wrap items-start gap-2'>
            <div className='grid min-w-0 flex-1 grid-cols-1 gap-2 sm:grid-cols-[repeat(auto-fit,minmax(10rem,1fr))]'>
              {props.primaryFilters}
            </div>
            {props.advancedFilters != null && (
              <div className='flex shrink-0 items-center justify-end'>
                <Button
                  type='button'
                  variant='ghost'
                  onClick={() => setAdvancedOpen((open) => !open)}
                  aria-expanded={advancedOpen}
                  className={cn(
                    'text-muted-foreground hover:text-foreground gap-1 px-2',
                    props.hasAdvancedActiveFilters &&
                      !advancedOpen &&
                      'text-primary hover:text-primary'
                  )}
                >
                  {advancedOpen ? t('Collapse') : t('Expand')}
                  {activeAdvancedCount > 0 && (
                    <Badge className='ml-0.5 size-5 justify-center p-0 text-[10px]'>
                      {activeAdvancedCount}
                    </Badge>
                  )}
                  <ChevronDown
                    className={cn(
                      'size-3.5 transition-transform duration-200',
                      advancedOpen && 'rotate-180'
                    )}
                  />
                </Button>
              </div>
            )}
          </div>
          {advancedOpen && props.advancedFilters && (
            <div className='mt-2 grid grid-cols-1 gap-2 sm:grid-cols-[repeat(auto-fit,minmax(10rem,1fr))]'>
              {props.advancedFilters}
            </div>
          )}
        </>
      )}

      <div
        className={cn(
          'flex gap-2',
          !compact && 'mt-2',
          mobile ? 'flex-col' : 'flex-wrap items-center'
        )}
      >
        {props.renderActions?.(compact)}
        <div className='ms-auto flex flex-wrap items-center justify-end gap-1.5 sm:gap-2'>
          {overlay ? (
            <>
              <LogFiltersOverlay
                key={compact ? 'landscape' : 'mobile'}
                {...actions}
                compact={compact}
                filterCount={activeFilterCount}
              >
                {mobile && props.mobileFilters != null ? (
                  props.mobileFilters
                ) : (
                  <>
                    {props.primaryFilters}
                    {props.advancedFilters}
                  </>
                )}
              </LogFiltersOverlay>
              <SearchButton
                searchLoading={actions.searchLoading}
                onClick={actions.onSearch}
              />
            </>
          ) : (
            <FilterButtons {...actions} />
          )}
          <DataTableViewOptions table={props.table} />
        </div>
      </div>
    </div>
  )
}
