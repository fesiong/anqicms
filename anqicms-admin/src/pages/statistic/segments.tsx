import NewContainer from '@/components/NewContainer';
import {
  getStatisticSegmentOptions,
  getStatisticSegmentPresets,
  getStatisticSegmentReport,
} from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  DatePicker,
  Empty,
  Row,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import {
  buildStatisticRangeQuery,
  displayDash,
  downloadCsv,
} from './runtimeHelpers';

type SegmentFilter = {
  channel?: string;
  device?: string;
  page_group?: string;
  utm_source?: string;
  country?: string;
};

type SegmentRow = {
  day_key?: number;
  date?: string;
  pv?: number;
  visitors?: number;
  sessions?: number;
};

type SegmentReport = {
  start_day?: number;
  end_day?: number;
  clamped?: boolean;
  rows?: SegmentRow[];
  summary?: SegmentRow;
};

type SegmentPreset = {
  name: string;
  filter: SegmentFilter;
};

type SegmentOptions = {
  channels?: string[];
  devices?: string[];
  page_groups?: string[];
  countries?: string[];
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const EMPTY_FILTER: SegmentFilter = {};

const StatisticSegments: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [filter, setFilter] = useState<SegmentFilter>(EMPTY_FILTER);
  const [options, setOptions] = useState<SegmentOptions>({});
  const [presets, setPresets] = useState<SegmentPreset[]>([]);
  const [report, setReport] = useState<SegmentReport | null>(null);
  const [loading, setLoading] = useState<boolean>(false);

  const loadMeta = useCallback(async () => {
    try {
      const [optRes, presetRes] = await Promise.all([
        getStatisticSegmentOptions(),
        getStatisticSegmentPresets(),
      ]);
      if (optRes?.code === 0) {
        setOptions(optRes?.data || {});
      }
      if (presetRes?.code === 0) {
        setPresets(Array.isArray(presetRes?.data) ? presetRes.data : []);
      }
    } catch (e) {
      console.log('load segment meta failed', e);
    }
  }, []);

  const fetchReport = useCallback(
    async (nextRange: [Dayjs, Dayjs], nextFilter: SegmentFilter) => {
      setLoading(true);
      try {
        const query: any = {
          ...buildStatisticRangeQuery({
            start_date: nextRange[0].format('YYYY-MM-DD'),
            end_date: nextRange[1].format('YYYY-MM-DD'),
          }),
        };
        (Object.keys(nextFilter) as (keyof SegmentFilter)[]).forEach((key) => {
          const v = nextFilter[key];
          if (v) {
            query[key] = v;
          }
        });
        const res = await getStatisticSegmentReport(query);
        if (res?.code === 0) {
          setReport(res?.data || null);
        } else {
          message.error(res?.msg || t('statistic.runtime.request-failed'));
          setReport(null);
        }
      } catch (e) {
        console.log('load segment report failed', e);
        message.error(t('statistic.runtime.request-failed'));
        setReport(null);
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  useEffect(() => {
    loadMeta();
  }, [loadMeta]);

  useEffect(() => {
    fetchReport(range, filter);
  }, [range, filter, fetchReport]);

  const buildOptions = (list?: string[], prefix?: string) =>
    (list || []).map((v) => ({
      value: v,
      label: prefix ? `${prefix}${v}` : v,
    }));

  const columns = [
    {
      title: t('statistic.runtime.date'),
      dataIndex: 'date',
      key: 'date',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      key: 'pv',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      key: 'visitors',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.sessions'),
      dataIndex: 'sessions',
      key: 'sessions',
      render: (v: any) => displayDash(v),
    },
  ];

  const handleExport = () => {
    const rows = report?.rows || [];
    downloadCsv(
      `statistic-segments-${dayjs().format('YYYYMMDDHHmmss')}.csv`,
      [
        t('statistic.runtime.date'),
        t('statistic.runtime.pv'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.sessions'),
      ],
      rows.map((r) => [r.date || '', r.pv || 0, r.visitors || 0, r.sessions || 0]),
    );
  };

  return (
    <NewContainer onTabChange={() => fetchReport(range, filter)}>
      <Card style={{ marginBottom: 16 }}>
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message={t('statistic.runtime.segments.boundary')}
          />
          <Space wrap>
            <DatePicker.RangePicker
              value={range}
              allowClear={false}
              onChange={(values) => {
                if (values && values[0] && values[1]) {
                  setRange([values[0], values[1]]);
                }
              }}
            />
            <Button
              icon={<ReloadOutlined />}
              onClick={() => fetchReport(range, filter)}
            >
              {t('statistic.runtime.refresh')}
            </Button>
            <Button onClick={handleExport} disabled={!report?.rows?.length}>
              {t('statistic.runtime.export-csv')}
            </Button>
          </Space>
          <Space wrap>
            {(presets || []).map((p) => (
              <Tag.CheckableTag
                key={p.name}
                checked={
                  JSON.stringify(filter) === JSON.stringify(p.filter)
                }
                onChange={(checked) =>
                  setFilter(checked ? p.filter : EMPTY_FILTER)
                }
              >
                {p.name}
              </Tag.CheckableTag>
            ))}
          </Space>
          <Row gutter={[12, 12]}>
            <Col span={6}>
              <Select
                allowClear
                placeholder={t('statistic.runtime.segments.channel')}
                style={{ width: '100%' }}
                value={filter.channel}
                options={buildOptions(options.channels)}
                onChange={(v) => setFilter((f) => ({ ...f, channel: v }))}
              />
            </Col>
            <Col span={6}>
              <Select
                allowClear
                placeholder={t('statistic.runtime.segments.device')}
                style={{ width: '100%' }}
                value={filter.device}
                options={buildOptions(options.devices)}
                onChange={(v) => setFilter((f) => ({ ...f, device: v }))}
              />
            </Col>
            <Col span={6}>
              <Select
                allowClear
                placeholder={t('statistic.runtime.segments.page-group')}
                style={{ width: '100%' }}
                value={filter.page_group}
                options={buildOptions(options.page_groups)}
                onChange={(v) => setFilter((f) => ({ ...f, page_group: v }))}
              />
            </Col>
            <Col span={6}>
              <Select
                allowClear
                placeholder={t('statistic.runtime.segments.country')}
                style={{ width: '100%' }}
                value={filter.country}
                options={buildOptions(options.countries)}
                onChange={(v) => setFilter((f) => ({ ...f, country: v }))}
              />
            </Col>
          </Row>
        </Space>
      </Card>
      <Card>
        {report?.clamped && (
          <Alert
            type="warning"
            showIcon
            message={t('statistic.runtime.segments.clamped')}
            style={{ marginBottom: 16 }}
          />
        )}
        <Row gutter={16} style={{ marginBottom: 16 }}>
          <Col span={8}>
            <Statistic
              title={t('statistic.runtime.pv')}
              value={report?.summary?.pv ?? 0}
            />
          </Col>
          <Col span={8}>
            <Statistic
              title={t('statistic.runtime.visitors')}
              value={report?.summary?.visitors ?? 0}
            />
          </Col>
          <Col span={8}>
            <Statistic
              title={t('statistic.runtime.sessions')}
              value={report?.summary?.sessions ?? 0}
            />
          </Col>
        </Row>
        <Table
          rowKey={(r) => String(r.day_key || r.date)}
          loading={loading}
          columns={columns}
          dataSource={report?.rows || []}
          pagination={false}
          locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} /> }}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticSegments;
