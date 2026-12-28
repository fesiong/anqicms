import NewContainer from '@/components/NewContainer';
import { useRemotePlaceSearch } from '@/utils/useRemotePlaceSearch';
import {
  getGeoCrawlDaily,
  getGeoCrawlDetail,
  getGeoReferrer,
} from '@/services/statistic';
import { ProColumns, ProTable } from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { DatePicker, Drawer, Select, Space, Table, Tabs, Tag } from 'antd';
import dayjs from 'dayjs';
import React, { useState } from 'react';

type CrawlRow = {
  statistic_date: string;
  vendor: string;
  kind: string;
  place_id: number;
  place_title?: string;
  place_link?: string;
  requests: number;
  bytes: number;
  codes: Record<string, number>;
  paths: Array<{
    path: string;
    requests: number;
    bytes: number;
    codes: Record<string, number>;
  }>;
};

type ReferrerRow = {
  source: string;
  requests: number;
  bytes: number;
  hosts: Record<string, number>;
};

function formatBytes(bytes: number): string {
  if (!bytes || bytes < 0) {
    return '0 B';
  }
  const units = ['B', 'KB', 'MB', 'GB'];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${units[unit]}`;
}

const StatisticAI: React.FC = () => {
  const intl = useIntl();
  const [activeTab, setActiveTab] = useState<'crawl' | 'referrer'>('crawl');
  const [detail, setDetail] = useState<CrawlRow | null>(null);
  const [detailDate, setDetailDate] = useState(dayjs().format('YYYYMMDD'));
  const [referrerDate, setReferrerDate] = useState(dayjs().format('YYYYMMDD'));
  const [placeFilter, setPlaceFilter] = useState<string>('');
  const {
    places,
    loading: placeLoading,
    rememberSelected,
    search: handlePlaceSearch,
  } = useRemotePlaceSearch();

  const handlePlaceChange = (value: string) => {
    setPlaceFilter(value);
    const selected = places.find((place: any) => String(place.id) === String(value));
    rememberSelected(selected || null);
  };

  const kindLabel = (kind: string) =>
    intl.formatMessage({
      id: `statistic.ai.kind.${kind}`,
      defaultMessage: kind,
    });
  const sourceLabel = (source: string) =>
    intl.formatMessage({
      id: `statistic.ai.source.${source}`,
      defaultMessage: source,
    });
  const placeLabel = (row: CrawlRow | null) => {
    if (!row) {
      return '';
    }
    if (!row.place_id) {
      return intl.formatMessage({ id: 'statistic.ai.place.main' });
    }
    return row.place_title || `#${row.place_id}`;
  };

  const openDetail = (row: CrawlRow) => {
    const date = dayjs(row.statistic_date).format('YYYYMMDD');
    setDetailDate(date);
    setDetail(row);
    getGeoCrawlDetail({
      date: row.statistic_date,
      vendor: row.vendor,
      kind: row.kind,
      place_id: row.place_id,
    })
      .then((res) => {
        if (res.data) {
          setDetail(res.data as CrawlRow);
        }
      })
      .catch(() => undefined);
  };

  const crawlColumns: ProColumns<CrawlRow>[] = [
    {
      title: intl.formatMessage({ id: 'statistic.ai.date' }),
      dataIndex: 'statistic_date',
      width: 130,
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.place' }),
      dataIndex: 'place_id',
      width: 160,
      render: (_, row) => placeLabel(row),
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.vendor' }),
      dataIndex: 'vendor',
      width: 150,
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.kind' }),
      dataIndex: 'kind',
      width: 120,
      render: (_, row) => <Tag>{kindLabel(row.kind)}</Tag>,
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.requests' }),
      dataIndex: 'requests',
      width: 110,
      sorter: (a, b) => a.requests - b.requests,
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.bytes' }),
      dataIndex: 'bytes',
      width: 130,
      render: (_, row) => formatBytes(row.bytes),
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.codes' }),
      dataIndex: 'codes',
      render: (_, row) => (
        <Space size={4} wrap>
          {Object.entries(row.codes || {}).map(([code, count]) => (
            <Tag key={code}>
              {code} × {count}
            </Tag>
          ))}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.paths' }),
      dataIndex: 'paths',
      valueType: 'option',
      width: 100,
      render: (_, row) => (
        <a onClick={() => openDetail(row)}>{(row.paths || []).length}</a>
      ),
    },
  ];

  const referrerColumns: ProColumns<ReferrerRow>[] = [
    {
      title: intl.formatMessage({ id: 'statistic.ai.source' }),
      dataIndex: 'source',
      width: 180,
      render: (_, row) => sourceLabel(row.source),
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.requests' }),
      dataIndex: 'requests',
      width: 130,
      sorter: (a, b) => a.requests - b.requests,
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.bytes' }),
      dataIndex: 'bytes',
      width: 150,
      render: (_, row) => formatBytes(row.bytes),
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.hosts' }),
      dataIndex: 'hosts',
      render: (_, row) => (
        <Space size={4} wrap>
          {Object.entries(row.hosts || {}).map(([host, count]) => (
            <Tag key={host}>
              {host} × {count}
            </Tag>
          ))}
        </Space>
      ),
    },
  ];

  return (
    <NewContainer
      onTabChange={(key) => {
        setActiveTab(key === 'referrer' ? 'referrer' : 'crawl');
      }}
    >
      <Tabs
        activeKey={activeTab}
        onChange={(key) => setActiveTab(key as 'crawl' | 'referrer')}
        tabBarStyle={{ marginBottom: 8 }}
        items={[
          {
            key: 'crawl',
            label: intl.formatMessage({ id: 'statistic.ai.crawl' }),
            children: (
              <ProTable<CrawlRow>
                rowKey={(row) =>
                  `${row.statistic_date}-${row.vendor}-${row.kind}-${row.place_id}`
                }
                search={false}
                headerTitle={intl.formatMessage({
                  id: 'statistic.ai.crawl.tips',
                })}
                columns={crawlColumns}
                params={{
                  place_id: placeFilter === '' ? undefined : Number(placeFilter),
                }}
                toolBarRender={() => [
                  <Select
                    key="place"
                    style={{ width: 220 }}
                    value={placeFilter}
                    showSearch
                    filterOption={false}
                    loading={placeLoading}
                    onSearch={handlePlaceSearch}
                    options={[
                      {
                        label: intl.formatMessage({
                          id: 'statistic.ai.place.all',
                        }),
                        value: '',
                      },
                      {
                        label: intl.formatMessage({
                          id: 'statistic.ai.place.main',
                        }),
                        value: '0',
                      },
                      ...places.map((place: any) => ({
                        label: place.title,
                        value: String(place.id),
                      })),
                    ]}
                    onChange={handlePlaceChange}
                  />,
                ]}
                request={async (params) => {
                  const query: Record<string, any> = { days: 30 };
                  if (
                    params?.place_id !== undefined &&
                    params?.place_id !== null
                  ) {
                    query.place_id = params.place_id;
                  }
                  const res = await getGeoCrawlDaily(query);
                  return { data: res.data || [], total: (res.data || []).length, success: true };
                }}
                pagination={{ pageSize: 20, showSizeChanger: true }}
                dateFormatter="string"
              />
            ),
          },
          {
            key: 'referrer',
            label: intl.formatMessage({ id: 'statistic.ai.referrer' }),
            children: (
              <ProTable<ReferrerRow>
                rowKey="source"
                search={false}
                headerTitle={intl.formatMessage({
                  id: 'statistic.ai.referrer.tips',
                })}
                columns={referrerColumns}
                params={{ date: referrerDate }}
                request={async (params) => {
                  const res = await getGeoReferrer({
                    date: params?.date || referrerDate,
                  });
                  return { data: res.data || [], total: (res.data || []).length, success: true };
                }}
                toolBarRender={() => [
                  <DatePicker
                    key="date"
                    allowClear={false}
                    value={dayjs(referrerDate, 'YYYYMMDD')}
                    onChange={(date) => {
                      if (date) {
                        setReferrerDate(date.format('YYYYMMDD'));
                      }
                    }}
                  />,
                ]}
                pagination={false}
              />
            ),
          },
        ]}
      />
      <Drawer
        open={!!detail}
        onClose={() => setDetail(null)}
        title={`${detail?.vendor || ''} · ${detail ? kindLabel(detail.kind) : ''} · ${detailDate}`}
        width={720}
      >
        <Space style={{ marginBottom: 12 }}>
          <span>{placeLabel(detail)}</span>
          {detail?.place_id && detail.place_link ? (
            <a href={detail.place_link} target="_blank" rel="noreferrer">
              {detail.place_link}
            </a>
          ) : null}
        </Space>
        <Table
          rowKey="path"
          size="small"
          pagination={false}
          dataSource={detail?.paths || []}
          columns={[
            {
              title: intl.formatMessage({ id: 'statistic.ai.path' }),
              dataIndex: 'path',
            },
            {
              title: intl.formatMessage({ id: 'statistic.ai.requests' }),
              dataIndex: 'requests',
            },
            {
              title: intl.formatMessage({ id: 'statistic.ai.bytes' }),
              dataIndex: 'bytes',
              render: (_, row) => formatBytes(row.bytes),
            },
            {
              title: intl.formatMessage({ id: 'statistic.ai.codes' }),
              dataIndex: 'codes',
              render: (_, row) =>
                Object.entries(row.codes || {})
                  .map(([code, count]) => `${code} × ${count}`)
                  .join(', '),
            },
          ]}
        />
      </Drawer>
    </NewContainer>
  );
};

export default StatisticAI;
