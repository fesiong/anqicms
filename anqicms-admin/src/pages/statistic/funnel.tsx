import NewContainer from '@/components/NewContainer';
import {
  getStatisticFunnel,
  getStatisticFunnelTemplates,
} from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  DatePicker,
  Empty,
  Select,
  Space,
  Table,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import {
  buildStatisticRangeQuery,
  displayDash,
  formatRate,
  statEventLabel,
} from './runtimeHelpers';

type FunnelStep = {
  name?: string;
  event_name?: string;
  sessions?: number;
  reach?: number;
  step_rate?: number;
  drop_off?: number;
  conversion?: number;
};

type FunnelReport = {
  template?: string;
  start_day?: number;
  end_day?: number;
  clamped?: boolean;
  truncated?: boolean;
  steps?: FunnelStep[];
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const StatisticFunnel: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [template, setTemplate] = useState<string>('lead');
  const [templates, setTemplates] = useState<Record<string, string[]>>({});
  const [report, setReport] = useState<FunnelReport | null>(null);
  const [loading, setLoading] = useState<boolean>(false);

  const loadTemplates = useCallback(async () => {
    try {
      const res = await getStatisticFunnelTemplates();
      if (res?.code === 0) {
        setTemplates(res?.data || {});
        const names = Object.keys(res?.data || {});
        if (names.length && !names.includes(template)) {
          setTemplate(names[0]);
        }
      }
    } catch (e) {
      console.log('load funnel templates failed', e);
    }
  }, [template]);

  const fetchReport = useCallback(
    async (nextRange: [Dayjs, Dayjs], nextTemplate: string) => {
      setLoading(true);
      try {
        const res = await getStatisticFunnel({
          ...buildStatisticRangeQuery({
            start_date: nextRange[0].format('YYYY-MM-DD'),
            end_date: nextRange[1].format('YYYY-MM-DD'),
          }),
          template: nextTemplate,
        });
        if (res?.code === 0) {
          setReport(res?.data || null);
        } else {
          message.error(res?.msg || t('statistic.runtime.request-failed'));
          setReport(null);
        }
      } catch (e) {
        console.log('load funnel report failed', e);
        message.error(t('statistic.runtime.request-failed'));
        setReport(null);
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  useEffect(() => {
    loadTemplates();
  }, [loadTemplates]);

  useEffect(() => {
    fetchReport(range, template);
  }, [range, template, fetchReport]);

  const columns = [
    {
      title: t('statistic.runtime.funnel.step'),
      dataIndex: 'name',
      key: 'name',
      render: (v: any, r: FunnelStep) => (
        <Space>
          <span>{displayDash(v)}</span>
          <span style={{ color: '#999', fontSize: 12 }}>
            {statEventLabel(r.event_name, t)}
          </span>
        </Space>
      ),
    },
    {
      title: t('statistic.runtime.funnel.sessions'),
      dataIndex: 'sessions',
      key: 'sessions',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.funnel.reach'),
      dataIndex: 'reach',
      key: 'reach',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.funnel.step-rate'),
      dataIndex: 'step_rate',
      key: 'step_rate',
      render: (v: any) => formatRate(Number(v) || 0),
    },
    {
      title: t('statistic.runtime.funnel.drop-off'),
      dataIndex: 'drop_off',
      key: 'drop_off',
      render: (v: any) => displayDash(v),
    },
    {
      title: t('statistic.runtime.funnel.conversion'),
      dataIndex: 'conversion',
      key: 'conversion',
      render: (v: any) => formatRate(Number(v) || 0),
    },
  ];

  return (
    <NewContainer onTabChange={() => fetchReport(range, template)}>
      <Card style={{ marginBottom: 16 }}>
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message={t('statistic.runtime.funnel.boundary')}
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
            <Select
              style={{ minWidth: 180 }}
              value={template}
              options={Object.keys(templates || {}).map((k) => ({
                value: k,
                label: t(`statistic.runtime.funnel.template.${k}`, k),
              }))}
              onChange={(v) => setTemplate(v)}
            />
            <Button
              icon={<ReloadOutlined />}
              onClick={() => fetchReport(range, template)}
            >
              {t('statistic.runtime.refresh')}
            </Button>
          </Space>
          {templates?.[template]?.length ? (
            <Space wrap>
              {templates[template].map((stepName, idx) => (
                <span key={stepName}>
                  {idx > 0 ? ' → ' : ''}
                  {stepName}
                </span>
              ))}
            </Space>
          ) : null}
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
        {report?.truncated && (
          <Alert
            type="warning"
            showIcon
            message={t('statistic.runtime.funnel.truncated')}
            style={{ marginBottom: 16 }}
          />
        )}
        <Table
          rowKey={(r) => String(r.event_name || r.name)}
          loading={loading}
          columns={columns}
          dataSource={report?.steps || []}
          pagination={false}
          locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} /> }}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticFunnel;
