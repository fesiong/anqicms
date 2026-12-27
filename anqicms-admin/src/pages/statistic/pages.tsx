import NewContainer from '@/components/NewContainer';
import { getStatisticPageReport } from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { ActionType, ProColumns, ProTable } from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import {
  Button,
  Card,
  DatePicker,
  Empty,
  Input,
  Space,
  Typography,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useRef, useState } from 'react';
import {
  buildPageQuery,
  downloadCsv,
  formatDuration,
  formatRate,
} from './runtimeHelpers';

const { Text } = Typography;

type PageRow = {
  url_key: string;
  url_path?: string;
  page_id?: number;
  title?: string;
  pv?: number;
  visitors?: number;
  entries?: number;
  exits?: number;
  bounces?: number;
  bounce_rate?: number;
  duration_sum?: number;
  avg_duration?: number;
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

// CSV export walks all pages with the current filter/sort (backend caps
// pageSize at 200); stop after MAX_EXPORT_PAGES so a huge result cannot pin
// the browser tab in an endless request loop.
const EXPORT_PAGE_SIZE = 200;
const MAX_EXPORT_PAGES = 50; // 10,000 rows

const StatisticPages: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const actionRef = useRef<ActionType>();
  const sortRef = useRef<any>({});
  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [keywordInput, setKeywordInput] = useState<string>('');
  const [keyword, setKeyword] = useState<string>('');
  const [exporting, setExporting] = useState<boolean>(false);

  const handleRangeChange = (values: any) => {
    // RangePicker has allowClear={false}; keep the previous range on empty.
    if (values?.[0] && values?.[1]) {
      setRange([values[0], values[1]]);
    }
  };

  const queryParams = {
    start_date: range[0].format('YYYY-MM-DD'),
    end_date: range[1].format('YYYY-MM-DD'),
    keyword,
  };

  const handleRequest = async (params: any, sort: any) => {
    sortRef.current = sort || {};
    const query = buildPageQuery({
      start_date: params?.start_date ?? queryParams.start_date,
      end_date: params?.end_date ?? queryParams.end_date,
      current: params?.current,
      pageSize: params?.pageSize,
      keyword: params?.keyword ?? keyword,
      sort,
    });
    try {
      const res = await getStatisticPageReport(query);
      if (res?.code !== 0) {
        message.error(res?.msg || t('statistic.runtime.request-failed'));
        return { data: [], total: 0, success: false };
      }
      const list = Array.isArray(res?.data) ? (res.data as PageRow[]) : [];
      return { data: list, total: Number(res?.total) || 0, success: true };
    } catch (e) {
      console.log('fetch page report failed', e);
      message.error(t('statistic.runtime.request-failed'));
      return { data: [], total: 0, success: false };
    }
  };

  // Fetches every page matching the current filter/sort so the CSV contains
  // the whole report rather than only the page currently shown in the table.
  const fetchAllRows = async (): Promise<{
    rows: PageRow[];
    total: number;
    truncated: boolean;
  }> => {
    const all: PageRow[] = [];
    let total = 0;
    for (let page = 1; page <= MAX_EXPORT_PAGES; page += 1) {
      const query = buildPageQuery({
        start_date: range[0].format('YYYY-MM-DD'),
        end_date: range[1].format('YYYY-MM-DD'),
        current: page,
        pageSize: EXPORT_PAGE_SIZE,
        keyword,
        sort: sortRef.current,
      });
      const res = await getStatisticPageReport(query);
      if (res?.code !== 0) {
        throw new Error(res?.msg || 'request failed');
      }
      const list = Array.isArray(res?.data) ? (res.data as PageRow[]) : [];
      total = Number(res?.total) || 0;
      all.push(...list);
      if (list.length < EXPORT_PAGE_SIZE || all.length >= total) {
        return { rows: all, total, truncated: false };
      }
    }
    return { rows: all, total, truncated: all.length < total };
  };

  const handleExport = async () => {
    if (exporting) {
      return;
    }
    setExporting(true);
    try {
      const { rows: allRows, total, truncated } = await fetchAllRows();
      if (!allRows.length) {
        message.info(t('statistic.runtime.empty'));
        return;
      }
      const header = [
        t('statistic.runtime.url-path'),
        t('statistic.runtime.title'),
        t('statistic.runtime.pv'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.entries'),
        t('statistic.runtime.exits'),
        t('statistic.runtime.bounces'),
        t('statistic.runtime.bounce-rate'),
        t('statistic.runtime.avg-duration'),
      ];
      const body = allRows.map((row) => [
        row.url_path || '',
        row.title || '',
        Number(row.pv) || 0,
        Number(row.visitors) || 0,
        Number(row.entries) || 0,
        Number(row.exits) || 0,
        Number(row.bounces) || 0,
        formatRate(row.bounce_rate),
        formatDuration(row.avg_duration),
      ]);
      downloadCsv(
        `statistic-pages-${dayjs().format('YYYYMMDD')}.csv`,
        header,
        body,
      );
      if (truncated) {
        message.warning(
          t('statistic.runtime.export-truncated', undefined, {
            count: allRows.length,
            total,
          }),
        );
      } else {
        message.success(t('statistic.export-success'));
      }
    } catch (e) {
      console.log('export page report failed', e);
      message.error(t('statistic.runtime.request-failed'));
    } finally {
      setExporting(false);
    }
  };

  const columns: ProColumns<PageRow>[] = [
    {
      title: t('statistic.runtime.url-path'),
      dataIndex: 'url_path',
      width: 260,
      ellipsis: true,
      render: (_, row) => row.url_path || '-',
    },
    {
      title: t('statistic.runtime.title'),
      dataIndex: 'title',
      ellipsis: true,
      render: (_, row) => row.title || '-',
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      width: 100,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row.pv) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 110,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row.visitors) || 0,
    },
    {
      title: t('statistic.runtime.entries'),
      dataIndex: 'entries',
      width: 100,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row.entries) || 0,
    },
    {
      title: t('statistic.runtime.exits'),
      dataIndex: 'exits',
      width: 100,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row.exits) || 0,
    },
    {
      title: t('statistic.runtime.bounces'),
      dataIndex: 'bounces',
      width: 100,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row.bounces) || 0,
    },
    {
      title: t('statistic.runtime.bounce-rate'),
      dataIndex: 'bounce_rate',
      width: 120,
      align: 'right',
      render: (_, row) => formatRate(row.bounce_rate),
    },
    {
      title: t('statistic.runtime.avg-duration'),
      dataIndex: 'avg_duration',
      width: 130,
      align: 'right',
      render: (_, row) => formatDuration(row.avg_duration),
    },
  ];

  return (
    <NewContainer onTabChange={() => actionRef.current?.reload()}>
      <Card style={{ marginBottom: 16 }} bodyStyle={{ paddingBottom: 12 }}>
        <Space wrap size={12}>
          <DatePicker.RangePicker
            allowClear={false}
            value={range}
            format="YYYY-MM-DD"
            onChange={handleRangeChange}
          />
          <Input.Search
            allowClear
            style={{ width: 260 }}
            placeholder={t('statistic.runtime.keyword-placeholder')}
            value={keywordInput}
            onChange={(e) => {
              const value = e.target.value;
              setKeywordInput(value);
              if (!value) {
                setKeyword('');
              }
            }}
            onSearch={(value) => {
              setKeyword((value || '').trim());
            }}
          />
          <Button
            icon={<ReloadOutlined />}
            onClick={() => actionRef.current?.reload()}
          >
            {t('statistic.runtime.refresh')}
          </Button>
          <Button loading={exporting} onClick={handleExport}>
            {t('statistic.runtime.export-csv')}
          </Button>
          <Text type="secondary">{t('statistic.runtime.pages.tips')}</Text>
        </Space>
      </Card>

      <Card>
        <ProTable<PageRow>
          actionRef={actionRef}
          rowKey="url_key"
          search={false}
          options={false}
          params={queryParams}
          request={handleRequest}
          columns={columns}
          pagination={{
            showSizeChanger: true,
            showQuickJumper: true,
            defaultPageSize: 20,
          }}
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={t('statistic.runtime.empty')}
              />
            ),
          }}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticPages;
