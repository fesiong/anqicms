import NewContainer from '@/components/NewContainer';
import {
  deleteStatisticGoal,
  getStatisticEventReport,
  getStatisticGoalReport,
  getStatisticGoals,
  saveStatisticGoal,
} from '@/services/statistic';
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  DatePicker,
  Empty,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import type {
  GoalMergedRow,
  GoalRecord,
  GoalReportRow,
} from './runtimeHelpers';
import {
  GOAL_MATCH_TYPES,
  buildEventCsvRows,
  buildGoalReportCsvRows,
  buildGoalSavePayload,
  buildStatisticRangeQuery,
  displayDash,
  downloadCsv,
  mergeGoalReport,
  normalizeGoalMatchType,
  statEventDisplay,
} from './runtimeHelpers';

type EventRow = {
  event_name?: string;
  count?: number;
  visitors?: number;
  value_sum?: number;
};

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const StatisticEvents: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [events, setEvents] = useState<EventRow[]>([]);
  const [goals, setGoals] = useState<GoalRecord[]>([]);
  const [goalReport, setGoalReport] = useState<GoalReportRow[]>([]);
  const [loading, setLoading] = useState<boolean>(false);
  const [goalLoading, setGoalLoading] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [modalOpen, setModalOpen] = useState<boolean>(false);
  const [editingGoal, setEditingGoal] = useState<GoalMergedRow | null>(null);
  const [deletingId, setDeletingId] = useState<number | null>(null);
  const [form] = Form.useForm();

  const fetchReport = useCallback(
    async (nextRange: [Dayjs, Dayjs]) => {
      setLoading(true);
      const query = buildStatisticRangeQuery({
        start_date: nextRange[0].format('YYYY-MM-DD'),
        end_date: nextRange[1].format('YYYY-MM-DD'),
      });
      try {
        const [eventRes, reportRes] = await Promise.all([
          getStatisticEventReport(query),
          getStatisticGoalReport(query),
        ]);
        if (eventRes?.code === 0) {
          setEvents(Array.isArray(eventRes?.data) ? (eventRes.data as EventRow[]) : []);
        } else {
          message.error(eventRes?.msg || t('statistic.runtime.request-failed'));
          setEvents([]);
        }
        if (reportRes?.code === 0) {
          setGoalReport(
            Array.isArray(reportRes?.data)
              ? (reportRes.data as GoalReportRow[])
              : [],
          );
        } else {
          message.error(reportRes?.msg || t('statistic.runtime.request-failed'));
          setGoalReport([]);
        }
      } catch (e) {
        console.log('fetch event/goal report failed', e);
        message.error(t('statistic.runtime.request-failed'));
        setEvents([]);
        setGoalReport([]);
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  const fetchGoals = useCallback(async () => {
    setGoalLoading(true);
    try {
      const res = await getStatisticGoals();
      if (res?.code === 0) {
        setGoals(Array.isArray(res?.data) ? (res.data as GoalRecord[]) : []);
      } else {
        message.error(res?.msg || t('statistic.runtime.request-failed'));
        setGoals([]);
      }
    } catch (e) {
      console.log('fetch statistic goals failed', e);
      message.error(t('statistic.runtime.request-failed'));
      setGoals([]);
    } finally {
      setGoalLoading(false);
    }
  }, [intl]);

  useEffect(() => {
    fetchReport(range);
    fetchGoals();
  }, []);

  const refreshAll = () => {
    fetchReport(range);
    fetchGoals();
  };

  const handleTabChange = () => {
    fetchReport(range);
    fetchGoals();
  };

  const handleRangeChange = (values: any) => {
    // RangePicker has allowClear={false}; ignore empty controlled values.
    if (values?.[0] && values?.[1]) {
      const next: [Dayjs, Dayjs] = [values[0], values[1]];
      setRange(next);
      fetchReport(next);
    }
  };

  const matchTypeLabel = (value?: string) => {
    const type = normalizeGoalMatchType(value);
    return t(`statistic.runtime.events.match.${type}`, value || type);
  };

  const goalRows = mergeGoalReport(goals, goalReport);

  const openCreateGoal = () => {
    setEditingGoal(null);
    form.resetFields();
    form.setFieldsValue({
      name: '',
      match_type: 'event_match',
      pattern: '',
      value: 0,
      active: true,
    });
    setModalOpen(true);
  };

  const openEditGoal = (record: GoalMergedRow) => {
    setEditingGoal(record);
    form.resetFields();
    form.setFieldsValue({
      name: record.name || '',
      match_type: normalizeGoalMatchType(record.match_type),
      pattern: record.pattern || '',
      value: Number(record.value) || 0,
      active: record.active !== false,
    });
    setModalOpen(true);
  };

  const handleSaveGoal = async () => {
    let values: any;
    try {
      values = await form.validateFields();
    } catch (e) {
      return;
    }
    const payload = buildGoalSavePayload({
      ...values,
      ...(editingGoal?.id ? { id: editingGoal.id } : {}),
    });
    setSaving(true);
    try {
      const res = await saveStatisticGoal(payload);
      if (res?.code === 0) {
        message.success(t('statistic.runtime.events.save-success'));
        setModalOpen(false);
        setEditingGoal(null);
        await Promise.all([fetchGoals(), fetchReport(range)]);
      } else {
        message.error(res?.msg || t('statistic.runtime.events.save-failed'));
      }
    } catch (e) {
      console.log('save statistic goal failed', e);
      message.error(t('statistic.runtime.events.save-failed'));
    } finally {
      setSaving(false);
    }
  };

  const handleDeleteGoal = (record: GoalMergedRow) => {
    const id = Number(record?.id);
    if (!Number.isFinite(id) || id <= 0) {
      return;
    }
    Modal.confirm({
      title: t('statistic.runtime.events.delete-confirm', undefined, {
        name: displayDash(record?.name || record?.pattern),
      }),
      okText: t('statistic.runtime.delete'),
      cancelText: t('statistic.runtime.cancel'),
      okButtonProps: { danger: true },
      onOk: async () => {
        setDeletingId(id);
        try {
          const res = await deleteStatisticGoal({ id });
          if (res?.code === 0) {
            message.success(t('statistic.runtime.events.delete-success'));
            await Promise.all([fetchGoals(), fetchReport(range)]);
          } else {
            message.error(res?.msg || t('statistic.runtime.events.delete-failed'));
          }
        } catch (e) {
          console.log('delete statistic goal failed', e);
          message.error(t('statistic.runtime.events.delete-failed'));
        } finally {
          setDeletingId(null);
        }
      },
    });
  };

  const handleExportEvents = () => {
    const rows = buildEventCsvRows(events, (value) =>
      statEventDisplay(value, t),
    );
    if (!rows.length) {
      message.info(t('statistic.runtime.empty'));
      return;
    }
    downloadCsv(
      `statistic-events-${dayjs().format('YYYYMMDD')}.csv`,
      [
        t('statistic.runtime.events.event-name'),
        t('statistic.runtime.events.count'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.events.value-sum'),
      ],
      rows,
    );
    message.success(t('statistic.export-success'));
  };

  const handleExportGoals = () => {
    const rows = buildGoalReportCsvRows(goalRows);
    if (!rows.length) {
      message.info(t('statistic.runtime.empty'));
      return;
    }
    downloadCsv(
      `statistic-goals-${dayjs().format('YYYYMMDD')}.csv`,
      [
        t('statistic.runtime.events.goal-name'),
        t('statistic.runtime.events.match-type'),
        t('statistic.runtime.events.pattern'),
        t('statistic.runtime.events.active'),
        t('statistic.runtime.events.conversions'),
        t('statistic.runtime.visitors'),
        t('statistic.runtime.events.value-sum'),
      ],
      rows,
    );
    message.success(t('statistic.export-success'));
  };

  const emptyLocale = {
    emptyText: (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={t('statistic.runtime.empty')}
      />
    ),
  };

  const eventColumns: any[] = [
    {
      title: t('statistic.runtime.events.event-name'),
      dataIndex: 'event_name',
      ellipsis: true,
      render: (_: any, row: EventRow) => statEventDisplay(row?.event_name, t),
    },
    {
      title: t('statistic.runtime.events.count'),
      dataIndex: 'count',
      width: 120,
      align: 'right',
      render: (_: any, row: EventRow) => Number(row?.count) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 120,
      align: 'right',
      render: (_: any, row: EventRow) => Number(row?.visitors) || 0,
    },
    {
      title: t('statistic.runtime.events.value-sum'),
      dataIndex: 'value_sum',
      width: 120,
      align: 'right',
      render: (_: any, row: EventRow) => Number(row?.value_sum) || 0,
    },
  ];

  const goalColumns: any[] = [
    {
      title: t('statistic.runtime.events.goal-name'),
      dataIndex: 'name',
      ellipsis: true,
      render: (_: any, row: GoalMergedRow) => displayDash(row?.name),
    },
    {
      title: t('statistic.runtime.events.match-type'),
      dataIndex: 'match_type',
      width: 160,
      render: (_: any, row: GoalMergedRow) => matchTypeLabel(row?.match_type),
    },
    {
      title: t('statistic.runtime.events.pattern'),
      dataIndex: 'pattern',
      ellipsis: true,
      render: (_: any, row: GoalMergedRow) => displayDash(row?.pattern),
    },
    {
      title: t('statistic.runtime.events.value'),
      dataIndex: 'value',
      width: 100,
      align: 'right',
      render: (_: any, row: GoalMergedRow) => Number(row?.value) || 0,
    },
    {
      title: t('statistic.runtime.events.active'),
      dataIndex: 'active',
      width: 90,
      render: (_: any, row: GoalMergedRow) => (
        <Tag color={row?.active === false ? 'default' : 'green'}>
          {row?.active === false
            ? t('statistic.runtime.events.active-off')
            : t('statistic.runtime.events.active-on')}
        </Tag>
      ),
    },
    {
      title: t('statistic.runtime.events.conversions'),
      dataIndex: 'conversions',
      width: 100,
      align: 'right',
      render: (_: any, row: GoalMergedRow) => Number(row?.conversions) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 100,
      align: 'right',
      render: (_: any, row: GoalMergedRow) => Number(row?.visitors) || 0,
    },
    {
      title: t('statistic.runtime.events.value-sum'),
      dataIndex: 'value_sum',
      width: 110,
      align: 'right',
      render: (_: any, row: GoalMergedRow) => Number(row?.value_sum) || 0,
    },
    {
      title: t('statistic.runtime.events.actions'),
      dataIndex: 'actions',
      width: 130,
      render: (_: any, row: GoalMergedRow) => {
        const rowId = Number(row?.id);
        return (
          <Space size={0}>
            <Button type="link" size="small" onClick={() => openEditGoal(row)}>
              {t('statistic.runtime.edit')}
            </Button>
            <Button
              type="link"
              size="small"
              danger
              loading={deletingId === rowId}
              onClick={() => handleDeleteGoal(row)}
            >
              {t('statistic.runtime.delete')}
            </Button>
          </Space>
        );
      },
    },
  ];

  return (
    <NewContainer onTabChange={handleTabChange}>
      <Alert
        type="info"
        showIcon
        message={t('statistic.runtime.events.tips')}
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
            onClick={refreshAll}
          >
            {t('statistic.runtime.refresh')}
          </Button>
        </Space>
      </Card>

      <Card
        title={t('statistic.runtime.events.title')}
        style={{ marginBottom: 16 }}
        extra={
          <Button onClick={handleExportEvents}>
            {t('statistic.runtime.export-csv')}
          </Button>
        }
      >
        <Table<EventRow>
          rowKey={(_, index) => `event-${index ?? 0}`}
          size="small"
          loading={loading}
          columns={eventColumns}
          dataSource={events}
          pagination={{ pageSize: 10, showSizeChanger: true }}
          locale={emptyLocale}
        />
      </Card>

      <Card
        title={t('statistic.runtime.events.goal-title')}
        extra={
          <Space>
            <Button onClick={handleExportGoals}>
              {t('statistic.runtime.export-csv')}
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={openCreateGoal}
            >
              {t('statistic.runtime.events.new-goal')}
            </Button>
          </Space>
        }
      >
        <Table<GoalMergedRow>
          rowKey={(row, index) => `goal-${row?.id ?? ''}-${index ?? 0}`}
          size="small"
          loading={loading || goalLoading}
          columns={goalColumns}
          dataSource={goalRows}
          pagination={{ pageSize: 10, showSizeChanger: true }}
          scroll={{ x: 1100 }}
          locale={emptyLocale}
        />
      </Card>

      <Modal
        open={modalOpen}
        forceRender
        title={
          editingGoal
            ? t('statistic.runtime.events.edit-goal')
            : t('statistic.runtime.events.new-goal')
        }
        okText={t('statistic.runtime.save')}
        cancelText={t('statistic.runtime.cancel')}
        confirmLoading={saving}
        onOk={handleSaveGoal}
        onCancel={() => {
          if (!saving) {
            setModalOpen(false);
            setEditingGoal(null);
          }
        }}
      >
        <Alert
          type="info"
          showIcon
          message={t('statistic.runtime.events.match-rules')}
          style={{ marginBottom: 16 }}
        />
        <Form
          form={form}
          layout="vertical"
          initialValues={{
            name: '',
            match_type: 'event_match',
            pattern: '',
            value: 0,
            active: true,
          }}
        >
          <Form.Item
            name="name"
            label={t('statistic.runtime.events.goal-name')}
            rules={[
              {
                required: true,
                whitespace: true,
                message: t('statistic.runtime.events.field-required'),
              },
            ]}
          >
            <Input maxLength={100} />
          </Form.Item>
          <Form.Item
            name="match_type"
            label={t('statistic.runtime.events.match-type')}
          >
            <Select
              options={GOAL_MATCH_TYPES.map((type) => ({
                value: type,
                label: matchTypeLabel(type),
              }))}
            />
          </Form.Item>
          <Form.Item
            name="pattern"
            label={t('statistic.runtime.events.pattern')}
            extra={t('statistic.runtime.events.pattern-hint')}
            rules={[
              {
                required: true,
                whitespace: true,
                message: t('statistic.runtime.events.field-required'),
              },
            ]}
          >
            <Input
              maxLength={255}
              placeholder={t('statistic.runtime.events.pattern-placeholder')}
            />
          </Form.Item>
          <Form.Item
            name="value"
            label={t('statistic.runtime.events.value')}
            extra={t('statistic.runtime.events.value-hint')}
          >
            <InputNumber min={0} precision={0} style={{ width: 200 }} />
          </Form.Item>
          <Form.Item
            name="active"
            valuePropName="checked"
            label={t('statistic.runtime.events.active')}
          >
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </NewContainer>
  );
};

export default StatisticEvents;
