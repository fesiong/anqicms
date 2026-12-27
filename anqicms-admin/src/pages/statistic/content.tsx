import NewContainer from '@/components/NewContainer';
import {
  exportStatisticReport,
  getStatisticContentReport,
} from '@/services/statistic';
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
  buildContentQuery,
  contentDisplayTitle,
  displayDash,
  downloadCsv,
} from './runtimeHelpers';

type ContentRow = {
  page_id?: number;
  url_path?: string;
  title?: string;
  pv?: number;
  visitors?: number;
  leads?: number;
  orders?: number;
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const StatisticContent: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const actionRef = useRef<ActionType>();
  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [keywordInput, setKeywordInput] = useState<string>('');
  const [keyword, setKeyword] = useState<string>('');
  const [loadedRows, setLoadedRows] = useState<ContentRow[]>([]);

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
    const query = buildContentQuery({
      start_date: params?.start_date ?? queryParams.start_date,
      end_date: params?.end_date ?? queryParams.end_date,
      current: params?.current,
      pageSize: params?.pageSize,
      keyword: params?.keyword ?? keyword,
      sort,
    });
    try {
      const res = await getStatisticContentReport(query);
      if (res?.code !== 0) {
        message.error(res?.msg || t('statistic.runtime.request-failed'));
        setLoadedRows([]);
        return { data: [], total: 0, success: false };
      }
      const list = Array.isArray(res?.data) ? (res.data as ContentRow[]) : [];
      setLoadedRows(list);
      return { data: list, total: Number(res?.total) || 0, success: true };
    } catch (e) {
      console.log('fetch content report failed', e);
      message.error(t('statistic.runtime.request-failed'));
      setLoadedRows([]);
      return { data: [], total: 0, success: false };
    }
  };

  const handleExport = async () => {
    // Export through the backend /statistic/export (type=content, up to 5000 rows)
    // so the CSV matches the report totals instead of only the current page.
    try {
      const res = await exportStatisticReport({
        type: 'content',
        start_date: range[0].format('YYYY-MM-DD'),
        end_date: range[1].format('YYYY-MM-DD'),
        keyword,
      });
      if (res?.code !== 0) {
        message.error(res?.msg || t('statistic.export-failed'));
        return;
      }
      const header = Array.isArray(res?.data?.header) ? res.data.header : [];
      const rows = Array.isArray(res?.data?.content) ? res.data.content : [];
      if (!header.length && !rows.length) {
        message.info(t('statistic.runtime.empty'));
        return;
      }
      downloadCsv(
        `statistic-content-${dayjs().format('YYYYMMDD')}.csv`,
        header,
        rows,
      );
      message.success(t('statistic.export-success'));
    } catch (e) {
      console.log('export content report failed', e);
      message.error(t('statistic.export-failed'));
    }
  };

  const columns: ProColumns<ContentRow>[] = [
    {
      title: t('statistic.runtime.title'),
      dataIndex: 'title',
      ellipsis: true,
      render: (_, row) => contentDisplayTitle(row),
    },
    {
      title: t('statistic.runtime.url-path'),
      dataIndex: 'url_path',
      width: 260,
      ellipsis: true,
      render: (_, row) => displayDash(row?.url_path),
    },
    {
      title: t('statistic.runtime.content.page-id'),
      dataIndex: 'page_id',
      width: 100,
      align: 'right',
      render: (_, row) => Number(row?.page_id) || 0,
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      width: 110,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row?.pv) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 110,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row?.visitors) || 0,
    },
    {
      title: t('statistic.runtime.content.leads'),
      dataIndex: 'leads',
      width: 130,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row?.leads) || 0,
    },
    {
      title: t('statistic.runtime.content.orders'),
      dataIndex: 'orders',
      width: 110,
      align: 'right',
      sorter: true,
      render: (_, row) => Number(row?.orders) || 0,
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
            style={{ width: 280 }}
            placeholder={t('statistic.runtime.content.keyword-placeholder')}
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
          <Button onClick={handleExport}>
            {t('statistic.runtime.export-csv')}
          </Button>
          <Typography.Text type="secondary">
            {t('statistic.runtime.content.tips')}
          </Typography.Text>
        </Space>
      </Card>

      <Card>
        <ProTable<ContentRow>
          actionRef={actionRef}
          rowKey={(row) =>
            String(row?.page_id ?? '') ||
            `${row?.url_path || ''}-${row?.title || ''}`
          }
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

export default StatisticContent;
