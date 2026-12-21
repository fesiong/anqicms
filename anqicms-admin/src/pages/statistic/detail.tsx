import NewContainer from '@/components/NewContainer';
import {
  exportStatisticDetail,
  getStatisticDates,
  getStatisticInfo,
} from '@/services/statistic';
import { exportFile } from '@/utils';
import { ActionType, ProColumns, ProTable } from '@ant-design/pro-components';
import { useIntl, useModel } from '@umijs/max';
import { Button, Card, message, Space } from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';

const StatisticDetail: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const { initialState } = useModel('@@initialState');
  const intl = useIntl();
  const [dates, setDates] = useState<string[]>([]);
  const [selectedDate, setSelectedDate] = useState('');
  const [type, setType] = useState<string>('traffic');
  const [newKey, setNewKey] = useState<string>('');
  const [exporting, setExporting] = useState<boolean>(false);

  const onTabChange = (key: string) => {
    getStatisticDates().then((res) => {
      setDates(res.data || []);
      setNewKey(key);
    });
  };

  useEffect(() => {
    const searchParams = new URLSearchParams(window.location.search);
    setType(searchParams.get('type') || 'traffic');
    getStatisticDates({}).then((res) => {
      setDates(res.data || []);
    });
    setSelectedDate(dayjs().format('YYYYMMDD'));
  }, []);

  const openLink = (text: string) => {
    let link = text;
    if (link.startsWith('http') === false) {
      link = (initialState?.system?.base_url || '') + link;
    }
    window.open(link);
  };

  const handleSelectDate = (item: string) => {
    setSelectedDate(item);
    actionRef.current?.reloadAndRest?.();
  };

  const handleExport = async () => {
    setExporting(true);
    try {
      const res = await exportStatisticDetail({
        date: selectedDate,
        type,
      });
      if (res.code === 0) {
        exportFile(res.data?.header, res.data?.content, 'xls');
        message.success(
          intl.formatMessage({ id: 'statistic.export-success' }),
        );
      } else {
        message.error(
          res.msg || intl.formatMessage({ id: 'statistic.export-failed' }),
        );
      }
    } catch (e) {
      message.error(intl.formatMessage({ id: 'statistic.export-failed' }));
    } finally {
      setExporting(false);
    }
  };

  const columns: ProColumns<any>[] = [
    {
      title: intl.formatMessage({ id: 'account.time' }),
      dataIndex: 'created_time',
      width: 160,
      render: (text, record) =>
        dayjs(record.created_time * 1000).format('YYYY-MM-DD HH:mm'),
    },
    {
      title: intl.formatMessage({ id: 'statistic.host' }),
      dataIndex: 'host',
    },
    {
      title: intl.formatMessage({ id: 'statistic.url' }),
      dataIndex: 'url',
      width: 200,
      ellipsis: true,
      render: (text, record) => (
        <div className="link" onClick={() => openLink(record.url)}>
          {text}
        </div>
      ),
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.path' }),
      dataIndex: 'path',
      width: 180,
      ellipsis: true,
      render: (text) => text || '-',
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.source' }),
      dataIndex: 'referer_source',
      width: 120,
      render: (text) =>
        text
          ? intl.formatMessage({
              id: `statistic.ai.source.${text}`,
              defaultMessage: text,
            })
          : '-',
    },
    {
      title: intl.formatMessage({ id: 'statistic.ai.bytes' }),
      dataIndex: 'bytes',
      width: 100,
      render: (text) => text || 0,
    },
    {
      title: 'IP',
      dataIndex: 'ip',
      width: 160,
    },
    {
      title: intl.formatMessage({ id: 'statistic.device' }),
      dataIndex: 'device',
      width: 100,
    },
    {
      title: intl.formatMessage({ id: 'statistic.spider-name' }),
      dataIndex: 'spider',
      width: 80,
    },
    {
      title: intl.formatMessage({ id: 'statistic.http-code' }),
      dataIndex: 'http_code',
      width: 80,
    },
    {
      title: intl.formatMessage({ id: 'statistic.user-agent' }),
      dataIndex: 'user_agent',
      ellipsis: true,
    },
  ];

  return (
    <NewContainer onTabChange={(key) => onTabChange(key)}>
      <Card key={newKey}>
        <ProTable<any>
          tableExtraRender={() => (
            <div className="statistic-dates">
              <Space wrap size={16}>
                {dates.map((item) => (
                  <Button
                    type={selectedDate === item ? 'primary' : 'default'}
                    key={item}
                    onClick={() => handleSelectDate(item)}
                  >
                    {item}
                  </Button>
                ))}
              </Space>
            </div>
          )}
          headerTitle={intl.formatMessage({ id: 'statistic.traffic.detail' })}
          actionRef={actionRef}
          toolBarRender={() => [
            <Button key="export" loading={exporting} onClick={handleExport}>
              {exporting
                ? intl.formatMessage({ id: 'statistic.exporting' })
                : intl.formatMessage({ id: 'statistic.export' })}
            </Button>,
          ]}
          rowKey="id"
          search={false}
          request={(params) => {
            params.date = selectedDate;
            params.type = type;
            return getStatisticInfo(params);
          }}
          columnsState={{
            persistenceKey: 'statistic-detail-table',
            persistenceType: 'localStorage',
          }}
          columns={columns}
          pagination={{
            showSizeChanger: true,
            showQuickJumper: true,
          }}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticDetail;
