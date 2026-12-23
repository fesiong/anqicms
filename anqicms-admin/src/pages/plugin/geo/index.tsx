import {
  applyGeoSeed,
  getGeoAuditReport,
  getGeoAuditReports,
  getGeoManualSuggestions,
  getGeoMonitorSetting,
  getGeoSeedData,
  type GeoApplySeedResult,
  type GeoAuditReport,
  type GeoManualSuggestion,
  type GeoMonitorSetting,
  type GeoSeedCandidate,
  type GeoSeedData,
} from '@/services';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Drawer,
  Empty,
  List,
  message,
  Result,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
} from 'antd';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import ActionLedgerTab from './components/ActionLedgerTab';
import type { GeoActionPreset } from './components/ActionFormDrawer';
import MonitorSettingDrawer from './components/MonitorSettingDrawer';
import QuestionBankTab from './components/QuestionBankTab';
import SampleBankTab from './components/SampleBankTab';
import SourceLedgerTab from './components/SourceLedgerTab';
import VisibilityOverviewTab from './components/VisibilityOverviewTab';
import { formatGeoTimestamp } from './utils';

const GATED_TABS = ['overview', 'questions', 'samples', 'sources', 'actions'];

const GeoPage: React.FC<{ deepLinkTab?: string }> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [settingOpen, setSettingOpen] = useState<boolean>(false);
  const [auditOpen, setAuditOpen] = useState<boolean>(false);
  const [currentReport, setCurrentReport] = useState<GeoAuditReport | null>(null);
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
              {tab.key === 'setting' ? <div /> : null}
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
                <GeoAuditTab
                  onOpenReport={(report) => {
                    setCurrentReport(report);
                    setAuditOpen(true);
                  }}
                  onAction={onNewAction}
                />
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
        open={settingOpen || activeTab === 'setting'}
        onClose={() => {
          setSettingOpen(false);
          if (activeTab === 'setting') {
            setActiveTab('seed');
          }
        }}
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

const GEO_SEED_FIELDS = [
  'name',
  'legal_name',
  'url',
  'logo',
  'description',
  'telephone',
  'email',
  'street_address',
  'address_locality',
  'address_region',
  'postal_code',
  'address_country',
  'geo_latitude',
  'geo_longitude',
];

const GEO_SEED_SOURCES = ['system', 'contact', 'json_ld'];

const GeoSeedTab: React.FC<{ onOpenSetting: () => void }> = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loading, setLoading] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [data, setData] = useState<GeoSeedData | null>(null);
  const [choices, setChoices] = useState<Record<string, string>>({});

  const fieldLabels: Record<string, string> = useMemo(() => {
    const labels: Record<string, string> = {};
    GEO_SEED_FIELDS.forEach((field) => {
      labels[field] = t(`plugin.geo.seed.field.${field}`);
    });
    return labels;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const sourceLabel = useCallback(
    (source: string) => {
      if (GEO_SEED_SOURCES.includes(source)) {
        return t(`plugin.geo.seed.source.${source}`);
      }
      return source;
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getGeoSeedData();
      const payload = (res?.data || null) as GeoSeedData | null;
      setData(payload);
      const init: Record<string, string> = {};
      (payload?.fields || []).forEach((item) => {
        init[item.field] = item.recommended_source || '';
      });
      setChoices(init);
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.common.loadFailed'));
    } finally {
      setLoading(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const onApply = async () => {
    const picked: Record<string, string> = {};
    Object.entries(choices).forEach(([field, source]) => {
      if (source) picked[field] = source;
    });
    if (Object.keys(picked).length === 0) {
      message.warning(t('plugin.geo.seed.warning'));
      return;
    }
    setSaving(true);
    try {
      const res = await applyGeoSeed({ choices: picked });
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.common.saveFailed'));
        return;
      }
      const result = (res.data || {}) as GeoApplySeedResult;
      const skipped = result.skipped || [];
      if (skipped.length > 0) {
        message.warning(
          t('plugin.geo.seed.skipped', {
            fields: skipped.map((f) => fieldLabels[f] || f).join('、'),
          }),
        );
      } else {
        message.success(res.msg || t('plugin.geo.common.saveSuccess'));
      }
      await load();
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.common.saveFailed'));
    } finally {
      setSaving(false);
    }
  };

  if (!data) {
    return (
      <div className="mt-normal">
        <Card size="small" loading={loading}>
          <Empty description={t('plugin.geo.common.loadFailed')} />
        </Card>
      </div>
    );
  }

  return (
    <div className="mt-normal">
      <Card size="small" loading={loading} title={t('plugin.geo.seed.intro')}>
        <p style={{ color: '#888', marginBottom: 12 }}>{t('plugin.geo.seed.hint')}</p>
        {data.resolved ? (
          <Result
            status="success"
            title={t('plugin.geo.seed.resolved', {
              time: formatGeoTimestamp(data.resolved_at),
            })}
          />
        ) : (
          <>
            <Table
              rowKey="field"
              size="small"
              pagination={false}
              dataSource={data.fields || []}
              columns={[
                {
                  title: t('plugin.geo.seed.col.field'),
                  dataIndex: 'field',
                  width: 120,
                  render: (v: string) => fieldLabels[v] || v,
                },
                {
                  title: t('plugin.geo.seed.col.system'),
                  key: 'system',
                  render: (_: any, row: GeoSeedCandidate) =>
                    row.sources?.system || '-',
                },
                {
                  title: t('plugin.geo.seed.col.contact'),
                  key: 'contact',
                  render: (_: any, row: GeoSeedCandidate) =>
                    row.sources?.contact || '-',
                },
                {
                  title: t('plugin.geo.seed.col.jsonld'),
                  key: 'json_ld',
                  render: (_: any, row: GeoSeedCandidate) =>
                    row.sources?.json_ld || '-',
                },
                {
                  title: t('plugin.geo.seed.col.current'),
                  dataIndex: 'current',
                  render: (v: string) => v || '-',
                },
                {
                  title: t('plugin.geo.seed.col.choose'),
                  key: 'choose',
                  width: 160,
                  render: (_: any, row: GeoSeedCandidate) => (
                    <Select
                      size="small"
                      style={{ width: 140 }}
                      value={choices[row.field] || undefined}
                      placeholder="-"
                      onChange={(value) =>
                        setChoices((prev) => ({ ...prev, [row.field]: value }))
                      }
                      options={GEO_SEED_SOURCES.map((src) => ({
                        label: sourceLabel(src),
                        value: src,
                        disabled: !(row.sources?.[src] || '').trim(),
                      }))}
                    />
                  ),
                },
              ]}
            />
            <div style={{ marginTop: 16 }}>
              <Space>
                <Button type="primary" loading={saving} onClick={onApply}>
                  {t('plugin.geo.seed.apply')}
                </Button>
                <span style={{ color: '#888' }}>{t('plugin.geo.seed.warning')}</span>
              </Space>
            </div>
          </>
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
  onOpenReport: (report: GeoAuditReport) => void;
  onAction: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoAuditReport[]>([]);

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
                  props.onOpenReport(row);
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
    const current = props.report;
    if (props.open && current?.id) {
      setLoading(true);
      getGeoAuditReport({ id: current.id })
        .then((res) => setReport(res.data || current))
        .catch((err: any) => message.error(err?.msg || t('plugin.geo.common.loadFailed')))
        .finally(() => setLoading(false));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.report?.id]);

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
