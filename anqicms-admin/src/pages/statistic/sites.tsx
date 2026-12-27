import NewContainer from '@/components/NewContainer';
import { getStatisticSites } from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Button,
  Card,
  Col,
  DatePicker,
  Empty,
  Row,
  Space,
  Statistic,
  Table,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import {
  buildStatisticRangeQuery,
  displayDash,
  downloadCsv,
} from './runtimeHelpers';

type SiteSummaryRow = {
  site_id?: number;
  site_name?: string;
  domain?: string;
  pv?: number;
  visitors?: number;
  sessions?: number;
  leads?: number;
  orders?: number;
};

type SitesReport = {
  start_day?: number;
  end_day?: number;
  rows?: SiteSummaryRow[];
  summary?: {
    pv?: number;
    visitors?: number;
    sessions?: number;
  };
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const StatisticSites: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [report, setReport] = useState<SitesReport | null>(null);
  const [loading, setLoading] = useState<boolean>(false);

  const fetchReport = useCallback(
    async (nextRange: [Dayjs, Dayjs]) => {
      setLoading(true);
      try {
        const res = await getStatisticSites(
          buildStatisticRangeQuery({
            start_date: nextRange[0].format('YYYY-MM-DD'),
            end_date: nextRange[1].format('YYYY-MM-DD'),
          }),
        );
        if (res?.code === 0) {
          setReport(res?.data || null);
        } else {
          message.error(res?.msg || t('statistic.runtime.request-failed'));
          setReport(null);
        }
      } catch (e) {
        console.log('load sites report failed', e);
        message.error(t('statistic.runtime.request-failed'));
        setReport(null);
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  useEffect(() => {
    fetchReport(range);
  }, [range, fetchReport]);

  const columns = [
    {
      title: t('statistic.runtime.sites.site'),
      dataIndex: 'site_name',
      key: 'site_name',
      render: (v: any, r: SiteSummaryRow) => (
        <Space direction="vertical" size={0}>
          <span>{displayDash(v)}</span>
          <span style={{ color: '#999', fontSize: 12 }}>
            {displayDash(r.domain)}
          </span>
        </Space>
      ),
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
    {
      title: t('statistic.runtime.sites.leads'),
      dataIndex: 'leads',
      key: 'leads',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.sites.orders'),
      dataIndex: 'orders',
      key: 'orders',
      render: (v: any) => displayDash(v),
    },
  ];

  const handleExport = () => {
    const rows = report?.rows || [];
    downloadCsv(
      `statistic-sites-${dayjs().format('YYYYMMDDHHmmss')}.csv`,
      [
        t('statistic.runtime.sites.site'),
        t('statistic.runtime.pv'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.sessions'),
        t('statistic.runtime.sites.leads'),
        t('statistic.runtime.sites.orders'),
      ],
      rows.map((r) => [
        `${r.site_name || ''} ${r.domain || ''}`.trim(),
        r.pv || 0,
        r.visitors || 0,
        r.sessions || 0,
        r.leads || 0,
        r.orders || 0,
      ]),
    );
  };

  return (
    <NewContainer onTabChange={() => fetchReport(range)}>
      <Card style={{ marginBottom: 16 }}>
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
            onClick={() => fetchReport(range)}
          >
            {t('statistic.runtime.refresh')}
          </Button>
          <Button onClick={handleExport} disabled={!report?.rows?.length}>
            {t('statistic.runtime.export-csv')}
          </Button>
        </Space>
      </Card>
      <Card>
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
          rowKey={(r) => String(r.site_id || r.domain)}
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

export default StatisticSites;
