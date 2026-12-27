import NewContainer from '@/components/NewContainer';
import {
  getStatisticCampaignReport,
  getStatisticSourceReport,
} from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  DatePicker,
  Empty,
  Space,
  Table,
  Tabs,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import { downloadCsv } from './runtimeHelpers';

type ChannelRow = {
  channel?: string;
  pv?: number;
  visitors?: number;
  sessions?: number;
};

type ReferrerRow = {
  channel?: string;
  referrer_host?: string;
  pv?: number;
  visitors?: number;
  sessions?: number;
};

type CampaignRow = {
  platform?: string;
  source?: string;
  medium?: string;
  campaign?: string;
  content?: string;
  term?: string;
  pv?: number;
  visitors?: number;
  sessions?: number;
  conversions?: number;
};

type SourceReport = {
  channels?: ChannelRow[];
  referrers?: ReferrerRow[];
};

type SourceTabKey = 'channels' | 'referrers' | 'campaigns';

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const StatisticSources: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [report, setReport] = useState<SourceReport | null>(null);
  const [campaigns, setCampaigns] = useState<CampaignRow[]>([]);
  const [loading, setLoading] = useState<boolean>(false);
  const [activeTab, setActiveTab] = useState<SourceTabKey>('channels');

  const fetchData = useCallback(async (nextRange: [Dayjs, Dayjs]) => {
    setLoading(true);
    try {
      const query = {
        start_date: nextRange[0].format('YYYY-MM-DD'),
        end_date: nextRange[1].format('YYYY-MM-DD'),
      };
      const [sourceRes, campaignRes] = await Promise.all([
        getStatisticSourceReport(query),
        getStatisticCampaignReport(query),
      ]);
      const sourceOk = sourceRes?.code === 0;
      const campaignOk = campaignRes?.code === 0;
      if (!sourceOk || !campaignOk) {
        message.error(
          sourceRes?.msg ||
            campaignRes?.msg ||
            t('statistic.runtime.request-failed'),
        );
      }
      setReport(
        sourceOk
          ? {
              channels: Array.isArray(sourceRes?.data?.channels)
                ? sourceRes.data.channels
                : [],
              referrers: Array.isArray(sourceRes?.data?.referrers)
                ? sourceRes.data.referrers
                : [],
            }
          : null,
      );
      setCampaigns(
        campaignOk && Array.isArray(campaignRes?.data)
          ? (campaignRes.data as CampaignRow[])
          : [],
      );
    } catch (e) {
      console.log('fetch source report failed', e);
      message.error(t('statistic.runtime.request-failed'));
      setReport(null);
      setCampaigns([]);
    } finally {
      setLoading(false);
    }
  }, [intl]);

  useEffect(() => {
    fetchData(range);
  }, []);

  const handleRangeChange = (values: any) => {
    // RangePicker has allowClear={false}; ignore empty controlled values.
    if (values?.[0] && values?.[1]) {
      const next: [Dayjs, Dayjs] = [values[0], values[1]];
      setRange(next);
      fetchData(next);
    }
  };

  const channelLabel = (channel?: string, fallback = '-') => {
    if (!channel) {
      return fallback;
    }
    return t(`statistic.channel.${channel}`, channel);
  };

  const channels = report?.channels || [];
  const referrers = report?.referrers || [];

  const columnsOf = (defs: any[]) => defs as any;

  const channelColumns: any[] = columnsOf([
    {
      title: t('statistic.runtime.channel'),
      dataIndex: 'channel',
      width: 180,
      render: (_: any, row: ChannelRow) => channelLabel(row.channel),
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      width: 110,
      align: 'right',
      render: (_: any, row: ChannelRow) => Number(row.pv) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 110,
      align: 'right',
      render: (_: any, row: ChannelRow) => Number(row.visitors) || 0,
    },
    {
      title: t('statistic.runtime.sessions'),
      dataIndex: 'sessions',
      width: 110,
      align: 'right',
      render: (_: any, row: ChannelRow) => Number(row.sessions) || 0,
    },
  ]);

  const referrerColumns: any[] = columnsOf([
    {
      title: t('statistic.runtime.channel'),
      dataIndex: 'channel',
      width: 160,
      render: (_: any, row: ReferrerRow) => channelLabel(row.channel),
    },
    {
      title: t('statistic.runtime.referrer-host'),
      dataIndex: 'referrer_host',
      ellipsis: true,
      render: (_: any, row: ReferrerRow) => row.referrer_host || '-',
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      width: 110,
      align: 'right',
      render: (_: any, row: ReferrerRow) => Number(row.pv) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 110,
      align: 'right',
      render: (_: any, row: ReferrerRow) => Number(row.visitors) || 0,
    },
    {
      title: t('statistic.runtime.sessions'),
      dataIndex: 'sessions',
      width: 110,
      align: 'right',
      render: (_: any, row: ReferrerRow) => Number(row.sessions) || 0,
    },
  ]);

  const campaignColumns: any[] = columnsOf([
    {
      title: t('statistic.runtime.platform'),
      dataIndex: 'platform',
      width: 130,
      render: (_: any, row: CampaignRow) => row.platform || '-',
    },
    {
      title: t('statistic.runtime.source'),
      dataIndex: 'source',
      width: 130,
      ellipsis: true,
      render: (_: any, row: CampaignRow) => row.source || '-',
    },
    {
      title: t('statistic.runtime.medium'),
      dataIndex: 'medium',
      width: 120,
      ellipsis: true,
      render: (_: any, row: CampaignRow) => row.medium || '-',
    },
    {
      title: t('statistic.runtime.campaign'),
      dataIndex: 'campaign',
      width: 160,
      ellipsis: true,
      render: (_: any, row: CampaignRow) => row.campaign || '-',
    },
    {
      title: t('statistic.runtime.content'),
      dataIndex: 'content',
      width: 140,
      ellipsis: true,
      render: (_: any, row: CampaignRow) => row.content || '-',
    },
    {
      title: t('statistic.runtime.term'),
      dataIndex: 'term',
      width: 130,
      ellipsis: true,
      render: (_: any, row: CampaignRow) => row.term || '-',
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      width: 100,
      align: 'right',
      render: (_: any, row: CampaignRow) => Number(row.pv) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 100,
      align: 'right',
      render: (_: any, row: CampaignRow) => Number(row.visitors) || 0,
    },
    {
      title: t('statistic.runtime.sessions'),
      dataIndex: 'sessions',
      width: 100,
      align: 'right',
      render: (_: any, row: CampaignRow) => Number(row.sessions) || 0,
    },
    {
      title: t('statistic.runtime.conversions'),
      dataIndex: 'conversions',
      width: 120,
      align: 'right',
      render: (_: any, row: CampaignRow) => Number(row.conversions) || 0,
    },
  ]);

  const emptyLocale = {
    emptyText: (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={t('statistic.runtime.empty')}
      />
    ),
  };

  const stamp = () => dayjs().format('YYYYMMDD');

  const handleExportChannels = () => {
    if (!channels.length) {
      message.info(t('statistic.runtime.empty'));
      return;
    }
    downloadCsv(
      `statistic-channels-${stamp()}.csv`,
      [
        t('statistic.runtime.channel'),
        t('statistic.runtime.pv'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.sessions'),
      ],
      channels.map((row) => [
        channelLabel(row.channel, ''),
        Number(row.pv) || 0,
        Number(row.visitors) || 0,
        Number(row.sessions) || 0,
      ]),
    );
  };

  const handleExportReferrers = () => {
    if (!referrers.length) {
      message.info(t('statistic.runtime.empty'));
      return;
    }
    downloadCsv(
      `statistic-referrers-${stamp()}.csv`,
      [
        t('statistic.runtime.channel'),
        t('statistic.runtime.referrer-host'),
        t('statistic.runtime.pv'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.sessions'),
      ],
      referrers.map((row) => [
        channelLabel(row.channel, ''),
        row.referrer_host || '',
        Number(row.pv) || 0,
        Number(row.visitors) || 0,
        Number(row.sessions) || 0,
      ]),
    );
  };

  const handleExportCampaigns = () => {
    if (!campaigns.length) {
      message.info(t('statistic.runtime.empty'));
      return;
    }
    downloadCsv(
      `statistic-campaigns-${stamp()}.csv`,
      [
        t('statistic.runtime.platform'),
        t('statistic.runtime.source'),
        t('statistic.runtime.medium'),
        t('statistic.runtime.campaign'),
        t('statistic.runtime.content'),
        t('statistic.runtime.term'),
        t('statistic.runtime.pv'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.sessions'),
        t('statistic.runtime.conversions'),
      ],
      campaigns.map((row) => [
        row.platform || '',
        row.source || '',
        row.medium || '',
        row.campaign || '',
        row.content || '',
        row.term || '',
        Number(row.pv) || 0,
        Number(row.visitors) || 0,
        Number(row.sessions) || 0,
        Number(row.conversions) || 0,
      ]),
    );
  };

  return (
    <NewContainer onTabChange={() => fetchData(range)}>
      <Alert
        type="info"
        showIcon
        message={t('statistic.runtime.sources.tips')}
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
            onClick={() => fetchData(range)}
          >
            {t('statistic.runtime.refresh')}
          </Button>
        </Space>
      </Card>

      <Card>
        <Tabs
          activeKey={activeTab}
          onChange={(key) => setActiveTab(key as SourceTabKey)}
          items={[
            {
              key: 'channels',
              label: t('statistic.runtime.channels'),
              children: (
                <>
                  <Space style={{ marginBottom: 12 }}>
                    <Button onClick={handleExportChannels}>
                      {t('statistic.runtime.export-csv')}
                    </Button>
                  </Space>
                  <Table<ChannelRow>
                    rowKey={(row) => row.channel || 'unknown'}
                    size="small"
                    loading={loading}
                    columns={channelColumns}
                    dataSource={channels}
                    pagination={{ pageSize: 10, showSizeChanger: true }}
                    locale={emptyLocale}
                  />
                </>
              ),
            },
            {
              key: 'referrers',
              label: t('statistic.runtime.referrers'),
              children: (
                <>
                  <Space style={{ marginBottom: 12 }}>
                    <Button onClick={handleExportReferrers}>
                      {t('statistic.runtime.export-csv')}
                    </Button>
                  </Space>
                  <Table<ReferrerRow>
                    rowKey={(row) => `${row.channel || ''}-${row.referrer_host || ''}`}
                    size="small"
                    loading={loading}
                    columns={referrerColumns}
                    dataSource={referrers}
                    pagination={{ pageSize: 10, showSizeChanger: true }}
                    locale={emptyLocale}
                  />
                </>
              ),
            },
            {
              key: 'campaigns',
              label: t('statistic.runtime.campaigns'),
              children: (
                <>
                  <Space style={{ marginBottom: 12 }}>
                    <Button onClick={handleExportCampaigns}>
                      {t('statistic.runtime.export-csv')}
                    </Button>
                  </Space>
                  <Table<CampaignRow>
                    rowKey={(row) =>
                      [
                        row.platform,
                        row.source,
                        row.medium,
                        row.campaign,
                        row.content,
                        row.term,
                      ].join('|')
                    }
                    size="small"
                    loading={loading}
                    columns={campaignColumns}
                    dataSource={campaigns}
                    pagination={{ pageSize: 10, showSizeChanger: true }}
                    scroll={{ x: 1200 }}
                    locale={emptyLocale}
                  />
                </>
              ),
            },
          ]}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticSources;
