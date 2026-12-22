import {
  getGeoAuditReport,
  getGeoAuditReports,
  getGeoManualSuggestions,
  getGeoMonitorSetting,
  getGeoSeedData,
  getGeoSeedResolve,
  saveGeoSeedResolve,
  type GeoAuditReport,
  type GeoManualSuggestion,
  type GeoMonitorSetting,
  type GeoSeedData,
  type GeoSeedResolve,
} from '@/services';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Drawer,
  Empty,
  Form,
  Input,
  List,
  message,
  Radio,
  Result,
  Row,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Upload,
} from 'antd';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import ActionLedgerTab from './components/ActionLedgerTab';
import type { GeoActionPreset } from './components/ActionFormDrawer';
import AuditReportDrawer from './components/AuditReportDrawer';
import MonitorSettingDrawer from './components/MonitorSettingDrawer';
import QuestionBankTab from './components/QuestionBankTab';
import SampleBankTab from './components/SampleBankTab';
import SourceLedgerTab from './components/SourceLedgerTab';
import VisibilityOverviewTab from './components/VisibilityOverviewTab';

const GATED_TABS = ['overview', 'questions', 'samples', 'sources', 'actions'];

const GeoPage: React.FC<{ deepLinkTab?: string }> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [settingOpen, setSettingOpen] = useState<boolean>(false);
  const [auditOpen, setAuditOpen] = useState<boolean>(false);
  const [activeTab, setActiveTab] = useState<string>('setting');
  const [sampleFilters, setSampleFilters] = useState<Record<string, any>>({});
  const [monitorSetting, setMonitorSetting] = useState<GeoMonitorSetting | undefined>(
    undefined,
  );
  const [settingLoaded, setSettingLoaded] = useState<boolean>(false);
  const [actionPreset, setActionPreset] = useState<GeoActionPreset | null>(null);

  const loadSetting = useCallback(async () => {
    try {
      const res = await getGeoMonitorSetting();
      setMonitorSetting((res.data || undefined) as GeoMonitorSetting | undefined);
    } catch {
      // 开关判定失败时按未启用处理，仍可进入设置抽屉开启。
      setMonitorSetting(undefined);
    } finally {
      setSettingLoaded(true);
    }
  }, []);

  useEffect(() => {
    loadSetting();
  }, [loadSetting]);

  const open = monitorSetting?.open === true;

  // 深链指向被隐藏页签时回落到可用页签。
  useEffect(() => {
    if (
      props.deepLinkTab &&
      GATED_TABS.includes(props.deepLinkTab) &&
      !open
    ) {
      setActiveTab('seed');
    }
  }, [props.deepLinkTab, open]);

  useEffect(() => {
    if (GATED_TABS.includes(activeTab) && !open) {
      setActiveTab('seed');
    }
  }, [activeTab, open]);

  const onNewAction = (preset: GeoActionPreset) => {
    setActionPreset(preset);
    setActiveTab('actions');
  };

  const handleDrillToSamples = (filters: Record<string, any>) => {
    setSampleFilters((prev) => ({ ...prev, ...filters }));
    setActiveTab('samples');
  };

  const allTabs = useMemo(
    () => [
      { key: 'seed', label: t('plugin.geo.tab.seed') },
      { key: 'setting', label: t('plugin.geo.monitor.title') },
      ...(open
        ? [
            { key: 'overview', label: t('plugin.geo.tab.overview') },
            { key: 'questions', label: t('plugin.geo.tab.questions') },
            { key: 'samples', label: t('plugin.geo.tab.samples') },
            { key: 'sources', label: t('plugin.geo.tab.sources') },
            { key: 'actions', label: t('plugin.geo.tab.actions') },
          ]
        : []),
      { key: 'manual', label: t('plugin.geo.tab.manual') },
      { key: 'audit', label: t('plugin.geo.tab.audit') },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [open],
  );

  return (
    <div className="mt-normal mb-normal">
      <Tabs
        activeKey={activeTab}
        onChange={setActiveTab}
        items={allTabs.map((tab) => ({
          key: tab.key,
          label: tab.label,
          children: (
            <div>
              {tab.key === 'seed' ? (
                <GeoSeedTab onOpenSetting={() => setSettingOpen(true)} />
              ) : null}
              {tab.key === 'setting' ? (
                <MonitorSettingDrawer
                  open
                  onClose={() => setActiveTab('seed')}
                  onSaved={loadSetting}
                />
              ) : null}
              {tab.key === 'overview' ? (
                <VisibilityOverviewTab
                  monitorSetting={monitorSetting}
                  onDrill={handleDrillToSamples}
                />
              ) : null}
              {tab.key === 'questions' ? (
                <QuestionBankTab
                  monitorSetting={monitorSetting}
                  onNewAction={onNewAction}
                />
              ) : null}
              {tab.key === 'samples' ? (
                <SampleBankTab
                  initialFilters={sampleFilters}
                  monitorSetting={monitorSetting}
                  onNewAction={onNewAction}
                />
              ) : null}
              {tab.key === 'sources' ? (
                <SourceLedgerTab onNewAction={onNewAction} />
              ) : null}
              {tab.key === 'actions' ? (
                <ActionLedgerTab
                  externalPreset={actionPreset}
                  onConsumePreset={() => setActionPreset(null)}
                />
              ) : null}
              {tab.key === 'manual' ? <GeoManualTab /> : null}
              {tab.key === 'audit' ? (
                <GeoAuditTab onOpenReport={() => setAuditOpen(true)} onAction={onNewAction} />
              ) : null}
            </div>
          ),
        }))}
      />

      {settingLoaded && !open ? (
        <Alert
          type="info"
          showIcon
          style={{ marginTop: 16 }}
          message={t('plugin.geo.overview.disabledTitle')}
          description={
            <Space direction="vertical" size={8}>
              <span>{t('plugin.geo.overview.disabledDesc')}</span>
              <Button type="primary" onClick={() => setSettingOpen(true)}>
                {t('plugin.geo.monitor.title')}
              </Button>
            </Space>
          }
        />
      ) : null}

      <MonitorSettingDrawer
        open={settingOpen}
        onClose={() => setSettingOpen(false)}
        onSaved={loadSetting}
      />
      <AuditReportDrawer
        open={auditOpen}
        report={currentReport}
        onClose={() => setAuditOpen(false)}
        onAction={onNewAction}
      />
    </div>
  );
};

// ===== Seed 迁移向导 =====

const GeoSeedTab: React.FC<{ onOpenSetting: () => void }> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loading, setLoading] = useState<boolean>(false);
  const [data, setData] = useState<GeoSeedData | null>(null);
  const [resolve, setResolve] = useState<GeoSeedResolve | null>(null);
  const [form] = Form.useForm();

  useEffect(() => {
    setLoading(true);
    getGeoSeedData()
      .then((res) => {
        setData(res.data);
        setResolve(res.resolve);
        const init: Record<string, any> = {};
        Object.entries(res.resolve || {}).forEach(([field, value]) => {
          init[field] = value?.source || 'system';
        });
        form.setFieldsValue(init);
      })
      .catch((err: any) => message.error(err?.msg || t('plugin.geo.common.loadFailed')))
      .finally(() => setLoading(false));
  }, [form]);

  const onApply = async (values: any) => {
    const res = await saveGeoSeedResolve(values);
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    const refreshed = await getGeoSeedResolve();
    setResolve(refreshed.resolve);
  };

  if (!data) return <Empty description={t('plugin.geo.common.loadFailed')} />;

  const fieldLabels: Record<string, string> = {
    name: t('plugin.geo.seed.field.name'),
    legal_name: t('plugin.geo.seed.field.legal_name'),
    url: t('plugin.geo.seed.field.url'),
    logo: t('plugin.geo.seed.field.logo'),
    description: t('plugin.geo.seed.field.description'),
    telephone: t('plugin.geo.seed.field.telephone'),
    email: t('plugin.geo.seed.field.email'),
    street_address: t('plugin.geo.seed.field.street_address'),
    address_locality: t('plugin.geo.seed.field.address_locality'),
    address_region: t('plugin.geo.seed.field.address_region'),
    postal_code: t('plugin.geo.seed.field.postal_code'),
    address_country: t('plugin.geo.seed.field.address_country'),
    geo_latitude: t('plugin.geo.seed.field.geo_latitude'),
    geo_longitude: t('plugin.geo.seed.field.geo_longitude'),
  };

  return (
    <div className="mt-normal">
      <Card size="small" loading={loading} title={t('plugin.geo.seed.intro')}>
        <p style={{ color: '#888', marginBottom: 12 }}>{t('plugin.geo.seed.hint')}</p>
        {resolve?.resolved ? (
          <Result
            status="success"
            title={t('plugin.geo.seed.resolved', { time: resolve.resolved_time })}
          />
        ) : (
          <Form form={form} layout="vertical" onFinish={onApply}>
            <Row gutter={[12, 12]}>
              {data.fields.map((field) => (
                <Col xs={24} md={12} key={field}>
                  <Form.Item name={field} label={fieldLabels[field] || field}>
                    <Select
                      options={[
                        { label: t('plugin.geo.seed.source.system'), value: 'system' },
                        { label: t('plugin.geo.seed.source.contact'), value: 'contact' },
                        { label: t('plugin.geo.seed.source.json_ld'), value: 'json_ld' },
                      ]}
                    />
                  </Form.Item>
                </Col>
              ))}
            </Row>
            <Form.Item>
              <Button type="primary" htmlType="submit">
                {t('plugin.geo.seed.apply')}
              </Button>
            </Form.Item>
          </Form>
        )}
      </Card>
    </div>
  );
};

// ===== 手动建议 =====

const GeoManualTab: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoManualSuggestion[]>([]);

  useEffect(() => {
    setLoading(true);
    getGeoManualSuggestions()
      .then((res) => setRows(res.data || []))
      .catch((err: any) => message.error(err?.msg || t('plugin.geo.common.loadFailed')))
      .finally(() => setLoading(false));
  }, []);

  return (
    <div className="mt-normal">
      <List
        loading={loading}
        dataSource={rows}
        locale={{ emptyText: <Empty description={t('plugin.geo.overview.empty')} /> }}
        renderItem={(row) => (
          <List.Item>
            <Descriptions size="small" column={2} style={{ width: '100%' }}>
              <Descriptions.Item label={t('plugin.geo.question.questionText')}>
                {row.question_text}
              </Descriptions.Item>
              <Descriptions.Item label={t('plugin.geo.common.priority')}>
                {row.priority}
              </Descriptions.Item>
              <Descriptions.Item span={2} label={t('plugin.geo.question.detail')}>
                {row.detail || '-'}
              </Descriptions.Item>
              <Descriptions.Item span={2} label={t('plugin.geo.action.suggestion')}>
                {row.suggestion || '-'}
              </Descriptions.Item>
            </Descriptions>
          </List.Item>
        )}
      />
    </div>
  );
};

// ===== 审计报告列表 =====

const GeoAuditTab: React.FC<{
  onOpenReport: () => void;
  onAction: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoAuditReport[]>([]);
  const [currentReport, setCurrentReport] = useState<GeoAuditReport | null>(null);

  useEffect(() => {
    setLoading(true);
    getGeoAuditReports()
      .then((res) => setRows(res.data || []))
      .catch((err: any) => message.error(err?.msg || t('plugin.geo.common.loadFailed')))
      .finally(() => setLoading(false));
  }, []);

  const statusTag = (status: string) => {
    const map: Record<string, { label: string; color: string }> = {
      pass: { label: t('plugin.geo.overview.auditStatus'), color: 'green' },
      fail: { label: t('plugin.geo.overview.auditFailReason'), color: 'red' },
      warn: { label: t('plugin.geo.question.status.paused'), color: 'orange' },
      partial: { label: t('plugin.geo.question.status.archived'), color: 'orange' },
    };
    const hit = map[status] || map.warn;
    return <Tag color={hit.color}>{hit.label}</Tag>;
  };

  return (
    <div className="mt-normal">
      <Table
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={rows}
        columns={[
          { title: t('plugin.geo.audit.id'), dataIndex: 'id', width: 80 },
          { title: t('plugin.geo.overview.auditTime'), dataIndex: 'created_time' },
          { title: t('plugin.geo.overview.auditScore'), dataIndex: 'score', width: 100 },
          { title: t('plugin.geo.overview.auditGrade'), dataIndex: 'grade', width: 100 },
          { title: t('plugin.geo.common.status'), dataIndex: 'status', width: 120, render: (v: string) => statusTag(v) },
          {
            title: t('plugin.geo.common.operation'),
            width: 120,
            render: (_: any, row: GeoAuditReport) => (
              <Button
                size="small"
                type="link"
                onClick={() => {
                  setCurrentReport(row);
                  props.onOpenReport();
                }}
              >
                {t('plugin.geo.question.detail')}
              </Button>
            ),
          },
        ]}
      />
    </div>
  );
};

// ===== 审计报告详情抽屉 =====

const AuditReportDrawer: React.FC<{
  open: boolean;
  report: GeoAuditReport | null;
  onClose: () => void;
  onAction: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [report, setReport] = useState<GeoAuditReport | null>(props.report);
  const [loading, setLoading] = useState<boolean>(false);

  useEffect(() => {
    setReport(props.report);
  }, [props.report]);

  useEffect(() => {
    if (props.open && report?.id) {
      setLoading(true);
      getGeoAuditReport({ id: report.id })
        .then((res) => setReport(res.data || report))
        .catch((err: any) => message.error(err?.msg || t('plugin.geo.common.loadFailed')))
        .finally(() => setLoading(false));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open]);

  const statusTag = (status: string) => {
    const map: Record<string, { label: string; color: string }> = {
      pass: { label: t('plugin.geo.overview.auditStatus'), color: 'green' },
      fail: { label: t('plugin.geo.overview.auditFailReason'), color: 'red' },
      warn: { label: t('plugin.geo.question.status.paused'), color: 'orange' },
      partial: { label: t('plugin.geo.question.status.archived'), color: 'orange' },
    };
    const hit = map[status] || map.warn;
    return <Tag color={hit.color}>{hit.label}</Tag>;
  };

  const resultColumns = [
    { title: t('plugin.geo.audit.check_id'), dataIndex: 'id', width: 120 },
    { title: t('plugin.geo.audit.check_name'), dataIndex: 'title' },
    {
      title: t('plugin.geo.common.status'),
      dataIndex: 'status',
      width: 100,
      render: (v: string) => statusTag(v),
    },
    { title: t('plugin.geo.audit.score'), dataIndex: 'score', width: 80 },
    { title: t('plugin.geo.audit.weight'), dataIndex: 'weight', width: 80 },
    { title: t('plugin.geo.audit.evidence'), dataIndex: 'evidence', ellipsis: true },
    { title: t('plugin.geo.action.suggestion'), dataIndex: 'suggestion', ellipsis: true },
    {
      title: t('plugin.geo.common.operation'),
      width: 140,
      render: (_: any, row: any) => {
        const actionable = !['pass', 'skip', 'n/a'].includes(row.status);
        return actionable ? (
          <Button
            size="small"
            type="link"
            onClick={() => {
              props.onAction({
                source_type: 'audit',
                audit_id: report?.id || 0,
                check_id: String(row.id || ''),
                title: (row.title || '').slice(0, 255),
                detail: [row.evidence || '', row.suggestion || '']
                  .filter(Boolean)
                  .join('\n'),
                suggestion: row.suggestion || '',
              });
            }}
          >
            {t('plugin.geo.action.fromAudit')}
          </Button>
        ) : null;
      },
    },
  ];

  const checks: any[] = report?.results || [];

  return (
    <Drawer
      title={t('plugin.geo.audit.title')}
      open={props.open}
      width={960}
      onClose={props.onClose}
      destroyOnClose
    >
      <Descriptions size="small" column={3} style={{ marginBottom: 16 }}>
        <Descriptions.Item label={t('plugin.geo.overview.auditScore')}>{report?.score}</Descriptions.Item>
        <Descriptions.Item label={t('plugin.geo.overview.auditGrade')}>{report?.grade}</Descriptions.Item>
        <Descriptions.Item label={t('plugin.geo.common.status')}>{report ? statusTag(report.status) : '-'}</Descriptions.Item>
      </Descriptions>
      <Table
        size="small"
        loading={loading}
        rowKey="id"
        dataSource={checks}
        columns={resultColumns as any}
        pagination={false}
      />
    </Drawer>
  );
};

export default GeoPage;
