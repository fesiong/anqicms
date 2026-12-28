import NewContainer from '@/components/NewContainer';
import {
  getStatisticOverview,
  getStatisticOverviewRealtimeReport,
} from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { Line } from '@ant-design/plots';
import { StatisticCard } from '@ant-design/pro-components';
import { history, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  DatePicker,
  Empty,
  Row,
  Space,
  Statistic,
  Table,
  Typography,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import {
  buildOverviewTrend,
  formatDuration,
  formatRate,
  statEventLabel,
} from './runtimeHelpers';

type OverviewSummary = {
  pv?: number;
  visitors?: number;
  sessions?: number;
  bounces?: number;
  bounce_rate?: number;
  events?: number;
  duration_sum?: number;
  avg_duration?: number;
  new_visitors?: number;
};

type OverviewRow = OverviewSummary & {
  day_key?: number;
  date?: string;
};

type OverviewReport = {
  start_day?: number;
  end_day?: number;
  list?: OverviewRow[];
  summary?: OverviewSummary;
};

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

type RealtimeReport = {
  online?: number;
  rows?: RealtimeRow[];
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const REALTIME_INTERVAL_MS = 30000;

const StatisticOverview: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [report, setReport] = useState<OverviewReport | null>(null);
  const [loading, setLoading] = useState<boolean>(false);
  const [realtime, setRealtime] = useState<RealtimeReport | null>(null);
  const [realtimeLoading, setRealtimeLoading] = useState<boolean>(false);

  const fetchOverview = useCallback(
    async (nextRange: [Dayjs, Dayjs]) => {
      setLoading(true);
      try {
        const res = await getStatisticOverview({
          start_date: nextRange[0].format('YYYY-MM-DD'),
          end_date: nextRange[1].format('YYYY-MM-DD'),
        });
        if (res?.code !== 0) {
          message.error(res?.msg || t('statistic.runtime.request-failed'));
          setReport(null);
          return;
        }
        setReport(res?.data || null);
      } catch (e) {
        console.log('fetch statistic overview failed', e);
        message.error(t('statistic.runtime.request-failed'));
        setReport(null);
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  const fetchRealtime = useCallback(
    async (showLoading = false) => {
      if (showLoading) {
        setRealtimeLoading(true);
      }
      try {
        const res = await getStatisticOverviewRealtimeReport({
          minutes: 5,
          limit: 20,
        });
        if (res?.code !== 0) {
          if (showLoading) {
            message.error(res?.msg || t('statistic.runtime.request-failed'));
          }
          return;
        }
        setRealtime(res?.data || null);
      } catch (e) {
        console.log('fetch statistic realtime failed', e);
        if (showLoading) {
          message.error(t('statistic.runtime.request-failed'));
        }
      } finally {
        if (showLoading) {
          setRealtimeLoading(false);
        }
      }
    },
    [intl],
  );

  useEffect(() => {
    fetchOverview(range);
    fetchRealtime(true);
    // Auto refresh the realtime block; cleanup stops the timer on unmount.
    const timer = setInterval(() => {
      fetchRealtime(false);
    }, REALTIME_INTERVAL_MS);
    return () => clearInterval(timer);
  }, []);

  const refreshAll = () => {
    fetchOverview(range);
    fetchRealtime(true);
  };

  const handleRangeChange = (values: any) => {
    // RangePicker has allowClear={false}; fall back to the default window when
    // a controlled empty value slips through.
    const next: [Dayjs, Dayjs] =
      values?.[0] && values?.[1] ? [values[0], values[1]] : defaultRange();
    setRange(next);
    fetchOverview(next);
  };

  const channelLabel = (channel?: string) => {
    if (!channel) {
      return '-';
    }
    return t(`statistic.channel.${channel}`, channel);
  };

  const summary = report?.summary || {};
  const list = report?.list || [];
  const trendData = buildOverviewTrend(list, {
    pv: t('statistic.runtime.pv'),
    visitors: t('statistic.runtime.visitors'),
    sessions: t('statistic.runtime.sessions'),
  });

  const trendConfig = {
    data: trendData,
    xField: 'date',
    yField: 'value',
    seriesField: 'name',
    colorField: 'name',
    smooth: true,
    height: 280,
    legend: { color: { position: 'top' } },
  };

  const realtimeColumns: any[] = [
    {
      title: t('statistic.runtime.realtime.time'),
      dataIndex: 'event_at',
      width: 100,
      render: (_: any, record: RealtimeRow) => {
        const ts = Number(record.event_at || record.created_time || 0);
        return ts ? dayjs(ts * 1000).format('HH:mm:ss') : '-';
      },
    },
    {
      title: t('statistic.runtime.realtime.event'),
      dataIndex: 'event_name',
      width: 120,
      render: (value: any) => (
        <span title={value || undefined}>{statEventLabel(value, t)}</span>
      ),
    },
    {
      title: t('statistic.runtime.realtime.url'),
      dataIndex: 'url_path',
      ellipsis: true,
      render: (value: any) => value || '-',
    },
    {
      title: t('statistic.runtime.realtime.channel'),
      dataIndex: 'channel',
      width: 110,
      render: (value: any) => channelLabel(value),
    },
    {
      title: t('statistic.runtime.realtime.referrer'),
      dataIndex: 'referrer',
      ellipsis: true,
      render: (value: any) => value || '-',
    },
    {
      title: t('statistic.runtime.realtime.device'),
      dataIndex: 'device',
      width: 90,
      render: (value: any) => value || '-',
    },
    {
      title: t('statistic.runtime.realtime.ip'),
      dataIndex: 'ip',
      width: 130,
      render: (value: any) => value || '-',
    },
  ];

  const summaryCards = [
    {
      key: 'pv',
      title: t('statistic.runtime.pv'),
      value: Number(summary.pv) || 0,
    },
    {
      key: 'visitors',
      title: t('statistic.runtime.visitors'),
      value: Number(summary.visitors) || 0,
    },
    {
      key: 'sessions',
      title: t('statistic.runtime.sessions'),
      value: Number(summary.sessions) || 0,
    },
    {
      key: 'bounce_rate',
      title: t('statistic.runtime.bounce-rate'),
      value: formatRate(summary.bounce_rate),
    },
    {
      key: 'avg_duration',
      title: t('statistic.runtime.avg-duration'),
      value: formatDuration(summary.avg_duration),
    },
    {
      key: 'new_visitors',
      title: t('statistic.runtime.new-visitors'),
      value: Number(summary.new_visitors) || 0,
    },
  ];

  return (
    <NewContainer onTabChange={() => refreshAll()}>
      <Alert
        type="info"
        showIcon
        message={t('statistic.runtime.overview.tips')}
        style={{ marginBottom: 16 }}
      />
      <Card style={{ marginBottom: 16 }} bodyStyle={{ paddingBottom: 12 }}>
        <Space wrap size={12}>
          <DatePicker.RangePicker
            allowClear={false}
            value={range}
            format="YYYY-MM-DD"
            onChange={handleRangeChange}
          />
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => refreshAll()}
          >
            {t('statistic.runtime.refresh')}
          </Button>
          <Button type="primary" onClick={() => history.push('/setting/statistic')}>
            {t('statistic.runtime.overview.go-setting')}
          </Button>
        </Space>
      </Card>

      <Row gutter={[16, 16]}>
        {summaryCards.map((item) => (
          <Col key={item.key} xs={24} sm={12} md={8} xl={4}>
            <StatisticCard
              loading={loading}
              statistic={{ title: item.title, value: item.value }}
            />
          </Col>
        ))}
      </Row>

      <Card
        title={t('statistic.runtime.overview.trend')}
        style={{ marginTop: 16 }}
        loading={loading}
      >
        {trendData.length > 0 ? (
          <Line {...trendConfig} />
        ) : (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={t('statistic.runtime.empty')}
          />
        )}
      </Card>

      <Card
        title={t('statistic.runtime.realtime.title')}
        style={{ marginTop: 16 }}
        extra={
          <Space>
            <Typography.Text type="secondary">
              {t('statistic.runtime.realtime.auto-refresh')}
            </Typography.Text>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={realtimeLoading}
              onClick={() => fetchRealtime(true)}
            >
              {t('statistic.runtime.refresh')}
            </Button>
          </Space>
        }
      >
        <Row gutter={[16, 16]} align="middle">
          <Col xs={24} md={6}>
            <Statistic
              title={t('statistic.runtime.realtime.online')}
              value={Number(realtime?.online) || 0}
            />
            <Typography.Text type="secondary">
              {t('statistic.runtime.realtime.window')}
            </Typography.Text>
          </Col>
        </Row>
        <Table<RealtimeRow>
          style={{ marginTop: 12 }}
          rowKey="id"
          size="small"
          loading={realtimeLoading}
          columns={realtimeColumns}
          dataSource={realtime?.rows || []}
          pagination={false}
          scroll={{ x: 900 }}
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={t('statistic.runtime.realtime.empty')}
              />
            ),
          }}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticOverview;
