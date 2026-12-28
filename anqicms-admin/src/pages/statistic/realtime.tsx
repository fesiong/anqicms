import NewContainer from '@/components/NewContainer';
import { getStatisticRealtime } from '@/services/statistic';
import {
  CaretRightOutlined,
  PauseOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Empty,
  Select,
  Space,
  Statistic,
  Table,
  Typography,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  REALTIME_DEFAULT_LIMIT,
  REALTIME_DEFAULT_MINUTES,
  REALTIME_MINUTE_OPTIONS,
  buildRealtimeQuery,
  displayDash,
  statEventLabel,
} from './runtimeHelpers';

type RealtimeRow = {
  id: number;
  event_name?: string;
  url_path?: string;
  page_id?: number;
  referrer?: string;
  channel?: string;
  source?: string;
  device?: string;
  ip?: string;
  event_at?: number;
  created_time?: number;
};

// Poll every 10 seconds; the effect cleanup clears the interval on unmount.
const REALTIME_POLL_INTERVAL_MS = 10000;

const StatisticRealtime: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [minutes, setMinutes] = useState<number>(REALTIME_DEFAULT_MINUTES);
  const [rows, setRows] = useState<RealtimeRow[]>([]);
  const [online, setOnline] = useState<number>(0);
  const [loading, setLoading] = useState<boolean>(false);
  const [paused, setPaused] = useState<boolean>(false);

  const minutesRef = useRef<number>(minutes);
  const pausedRef = useRef<boolean>(paused);

  const fetchRealtime = useCallback(
    async (showLoading = false) => {
      if (showLoading) {
        setLoading(true);
      }
      const query = buildRealtimeQuery({
        minutes: minutesRef.current,
        limit: REALTIME_DEFAULT_LIMIT,
      });
      try {
        const res = await getStatisticRealtime(query);
        if (res?.code !== 0) {
          if (showLoading) {
            message.error(res?.msg || t('statistic.runtime.request-failed'));
          }
          return;
        }
        const data = res?.data || {};
        setOnline(Number(data?.online) || 0);
        setRows(Array.isArray(data?.rows) ? (data.rows as RealtimeRow[]) : []);
      } catch (e) {
        console.log('fetch statistic realtime log failed', e);
        if (showLoading) {
          message.error(t('statistic.runtime.request-failed'));
        }
      } finally {
        if (showLoading) {
          setLoading(false);
        }
      }
    },
    [intl],
  );

  useEffect(() => {
    fetchRealtime(true);
    const timer = setInterval(() => {
      if (!pausedRef.current) {
        fetchRealtime(false);
      }
    }, REALTIME_POLL_INTERVAL_MS);
    return () => clearInterval(timer);
  }, [fetchRealtime]);

  const handleMinutesChange = (value: number) => {
    const next = Number(value) || REALTIME_DEFAULT_MINUTES;
    minutesRef.current = next;
    setMinutes(next);
    fetchRealtime(true);
  };

  const togglePaused = () => {
    const next = !pausedRef.current;
    pausedRef.current = next;
    setPaused(next);
    if (!next) {
      fetchRealtime(false);
    }
  };

  const channelLabel = (channel?: string, fallback = '-') => {
    if (!channel) {
      return fallback;
    }
    return t(`statistic.channel.${channel}`, channel);
  };

  const columns: any[] = [
    {
      title: t('statistic.runtime.realtime.time'),
      dataIndex: 'event_at',
      width: 100,
      render: (_: any, row: RealtimeRow) => {
        const ts = Number(row?.event_at || row?.created_time || 0);
        return ts ? dayjs(ts * 1000).format('HH:mm:ss') : '-';
      },
    },
    {
      title: t('statistic.runtime.realtime.event'),
      dataIndex: 'event_name',
      width: 130,
      ellipsis: true,
      render: (_: any, row: RealtimeRow) => (
        <span title={row?.event_name || undefined}>
          {statEventLabel(row?.event_name, t)}
        </span>
      ),
    },
    {
      title: t('statistic.runtime.realtime.url'),
      dataIndex: 'url_path',
      ellipsis: true,
      render: (_: any, row: RealtimeRow) => displayDash(row?.url_path),
    },
    {
      title: t('statistic.runtime.realtime.page-id'),
      dataIndex: 'page_id',
      width: 100,
      align: 'right',
      render: (_: any, row: RealtimeRow) => Number(row?.page_id) || 0,
    },
    {
      title: t('statistic.runtime.realtime.referrer-domain'),
      dataIndex: 'referrer',
      width: 180,
      ellipsis: true,
      render: (_: any, row: RealtimeRow) => displayDash(row?.referrer),
    },
    {
      title: t('statistic.runtime.realtime.channel'),
      dataIndex: 'channel',
      width: 110,
      render: (_: any, row: RealtimeRow) => channelLabel(row?.channel),
    },
    {
      title: t('statistic.runtime.realtime.utm-source'),
      dataIndex: 'source',
      width: 140,
      ellipsis: true,
      render: (_: any, row: RealtimeRow) => displayDash(row?.source),
    },
    {
      title: t('statistic.runtime.realtime.device'),
      dataIndex: 'device',
      width: 100,
      render: (_: any, row: RealtimeRow) => displayDash(row?.device),
    },
    {
      title: t('statistic.runtime.realtime.ip'),
      dataIndex: 'ip',
      width: 140,
      render: (_: any, row: RealtimeRow) => displayDash(row?.ip),
    },
  ];

  return (
    <NewContainer onTabChange={() => fetchRealtime(true)}>
      <Alert
        type="info"
        showIcon
        message={t('statistic.runtime.realtime.tips')}
        description={t('statistic.runtime.realtime.ip-mask-note')}
        style={{ marginBottom: 16 }}
      />
      <Card style={{ marginBottom: 16 }} bodyStyle={{ paddingBottom: 12 }}>
        <Space wrap size={12}>
          <Space size={8}>
            <Typography.Text>{t('statistic.runtime.realtime.minutes')}</Typography.Text>
            <Select
              style={{ width: 140 }}
              value={minutes}
              onChange={handleMinutesChange}
              options={REALTIME_MINUTE_OPTIONS.map((value) => ({
                value,
                label: t('statistic.runtime.realtime.minutes-option', undefined, {
                  minutes: value,
                }),
              }))}
            />
          </Space>
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => fetchRealtime(true)}
          >
            {t('statistic.runtime.refresh')}
          </Button>
          <Button
            icon={paused ? <CaretRightOutlined /> : <PauseOutlined />}
            onClick={togglePaused}
          >
            {paused
              ? t('statistic.runtime.realtime.resume')
              : t('statistic.runtime.realtime.pause')}
          </Button>
          <Typography.Text type="secondary">
            {paused
              ? t('statistic.runtime.realtime.paused-note')
              : t('statistic.runtime.realtime.auto-refresh-10s')}
          </Typography.Text>
        </Space>
      </Card>

      <Card style={{ marginBottom: 16 }}>
        <Statistic
          title={t('statistic.runtime.realtime.online-label', undefined, {
            minutes,
          })}
          value={online}
        />
      </Card>

      <Card>
        <Table<RealtimeRow>
          rowKey={(row, index) => String(row?.id ?? `row-${index ?? 0}`)}
          size="small"
          loading={loading}
          columns={columns}
          dataSource={rows}
          pagination={false}
          scroll={{ x: 1180 }}
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={t(
                  'statistic.runtime.realtime.empty-minutes',
                  undefined,
                  { minutes },
                )}
              />
            ),
          }}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticRealtime;
