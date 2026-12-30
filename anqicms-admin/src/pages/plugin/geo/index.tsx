import VipGate from '@/components/vipModal/VipGate';
import {
  applyGeoSeed,
  getGeoMonitorSetting,
  getGeoSeedData,
  pluginGeoAudit,
  pluginGeoAuditLatest,
  pluginGeoAuditReports,
  pluginGeoAuditStatus,
  pluginGeoReport,
  pluginGetGeoSetting,
  pluginSaveGeoSetting,
  type GeoApplySeedResult,
  type GeoAuditCheck,
  type GeoAuditReport,
  type GeoAuditSummary,
  type GeoMonitorSetting,
  type GeoSeedCandidate,
  type GeoSeedData,
  type GeoSetting,
} from '@/services';
import { FormattedMessage, useIntl, useSearchParams } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Empty,
  Input,
  List,
  message,
  Radio,
  Result,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
} from 'antd';
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import ActionLedgerTab from './components/ActionLedgerTab';
import type { GeoActionPreset } from './components/ActionFormDrawer';
import MonitorSettingForm from './components/MonitorSettingForm';
import QuestionBankTab from './components/QuestionBankTab';
import SampleBankTab from './components/SampleBankTab';
import SourceLedgerTab from './components/SourceLedgerTab';
import VisibilityOverviewTab from './components/VisibilityOverviewTab';
import { formatGeoTimestamp } from './utils';

const GATED_TABS = ['overview', 'questions', 'samples', 'sources', 'actions'];

const GEO_STATUS_MAP: Record<string, { labelKey: string; color: string }> = {
  pass: { labelKey: 'plugin.geo.status.pass', color: 'green' },
  partial: { labelKey: 'plugin.geo.status.partial', color: 'orange' },
  fail: { labelKey: 'plugin.geo.status.fail', color: 'red' },
  unknown: { labelKey: 'plugin.geo.status.unknown', color: 'default' },
};

const renderGeoStatus = (
  status: string,
  t: (id: string, defaultMessage?: string) => string,
) => {
  const hit = GEO_STATUS_MAP[status] || GEO_STATUS_MAP.unknown;
  return <Tag color={hit.color}>{t(hit.labelKey)}</Tag>;
};

const GeoContent: React.FC<{ deepLinkTab?: string }> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [searchParams] = useSearchParams();
  const deepLinkTab =
    props.deepLinkTab || searchParams.get('tab') || undefined;

  const [activeTab, setActiveTab] = useState<string>('seed');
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

  // 支持 /plugin/seo/geo?tab=setting / ?tab=audit 深链（向导与建站清单会用到）
  useEffect(() => {
    if (!deepLinkTab) return;
    const knownTabs = [
      'seed',
      'setting',
      'manual',
      'audit',
      ...(open ? GATED_TABS : []),
    ];
    if (knownTabs.includes(deepLinkTab)) {
      setActiveTab(deepLinkTab);
    }
  }, [deepLinkTab, open]);

  // 深链指向被隐藏页签时回落到可用页签。
  useEffect(() => {
    if (
      deepLinkTab &&
      GATED_TABS.includes(deepLinkTab) &&
      !open
    ) {
      setActiveTab('seed');
    }
  }, [deepLinkTab, open]);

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
        tabBarStyle={{ marginBottom: 24 }}
        items={allTabs.map((tab) => ({
          key: tab.key,
          label: tab.label,
          children: (
            <div>
              {tab.key === 'seed' ? <GeoSeedTab /> : null}
              {tab.key === 'setting' ? (
                <MonitorSettingForm onSaved={loadSetting} />
              ) : null}
              {tab.key === 'overview' ? (
                <VisibilityOverviewTab
                  monitorSetting={monitorSetting}
                  onDrill={handleDrillToSamples}
                  onOpenSetting={() => setActiveTab('setting')}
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
              {tab.key === 'audit' ? <GeoAuditTab onAction={onNewAction} /> : null}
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
              <Button type="primary" onClick={() => setActiveTab('setting')}>
                {t('plugin.geo.monitor.title')}
              </Button>
            </Space>
          }
        />
      ) : null}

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

const GeoSeedTab: React.FC = () => {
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
          intl.formatMessage(
            { id: 'plugin.geo.seed.skipped' },
            { fields: skipped.map((f) => fieldLabels[f] || f).join('、') },
          ),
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
          <>
            <Result
              status="success"
              title={intl.formatMessage(
                { id: 'plugin.geo.seed.resolved' },
                { time: formatGeoTimestamp(data.resolved_at) },
              )}
            />
            {Object.keys(data.choices || {}).length > 0 ? (
              <p style={{ color: '#888', marginBottom: 12 }}>
                {t('plugin.geo.seed.resolved.hint')}
              </p>
            ) : (
              <Alert
                type="info"
                showIcon
                style={{ marginBottom: 12 }}
                message={t('plugin.geo.seed.resolved.legacy')}
              />
            )}
            <Table
              rowKey="field"
              size="small"
              pagination={false}
              dataSource={data.fields || []}
              columns={[
                {
                  title: t('plugin.geo.seed.col.field'),
                  dataIndex: 'field',
                  width: 140,
                  render: (v: string) => fieldLabels[v] || v,
                },
                {
                  title: t('plugin.geo.seed.col.choose'),
                  key: 'chosen',
                  render: (_: any, row: GeoSeedCandidate) => {
                    const chosen = data.choices?.[row.field] || '';
                    if (!chosen) return '-';
                    const skipped = (data.skipped || []).includes(row.field);
                    return (
                      <Space size={4} wrap>
                        <Tag color={skipped ? 'orange' : 'blue'}>
                          {sourceLabel(chosen)}
                        </Tag>
                        {skipped ? (
                          <span style={{ color: '#888' }}>
                            {t('plugin.geo.seed.resolved.skippedTag')}
                          </span>
                        ) : null}
                      </Space>
                    );
                  },
                },
                {
                  title: t('plugin.geo.seed.col.current'),
                  dataIndex: 'current',
                  render: (v: string) => v || '-',
                },
              ]}
            />
          </>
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

// ===== 人工判读 =====

const GeoManualTab: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loading, setLoading] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [checks, setChecks] = useState<GeoAuditCheck[]>([]);
  const [verdicts, setVerdicts] = useState<
    Record<string, { verdict: string; note: string }>
  >({});

  const load = useCallback(async () => {
    setLoading(true);
    try {
      // 人工项来自最近一次审计报告的 manual 检查；已确认结论存在 GEO 设置的 manual 映射里。
      const [latestRes, settingRes] = await Promise.all([
        pluginGeoAuditLatest(),
        pluginGetGeoSetting(),
      ]);
      const report = (latestRes?.data || null) as GeoAuditReport | null;
      const manualChecks = (report?.results || []).filter((r) => r.manual);
      setChecks(manualChecks);
      const manual =
        ((settingRes?.data || {}) as GeoSetting).manual || {};
      const next: Record<string, { verdict: string; note: string }> = {};
      manualChecks.forEach((row) => {
        const saved = manual[row.id];
        next[row.id] = {
          verdict: saved?.verdict || '',
          note: saved?.note || '',
        };
      });
      setVerdicts(next);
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

  const onSave = async () => {
    setSaving(true);
    try {
      const settingRes = await pluginGetGeoSetting();
      const manual: Record<string, any> = {
        ...(((settingRes?.data || {}) as GeoSetting).manual || {}),
      };
      Object.entries(verdicts).forEach(([id, item]) => {
        manual[id] = {
          ...(manual[id] || {}),
          verdict: item.verdict || '',
          note: item.note || '',
        };
      });
      const res = await pluginSaveGeoSetting({ manual });
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.common.saveFailed'));
        return;
      }
      message.success(res.msg || t('plugin.geo.common.saveSuccess'));
      await load();
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.common.saveFailed'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="mt-normal">
      <Alert
        type="warning"
        showIcon
        style={{ marginBottom: 12 }}
        message={t('plugin.geo.manual.warning')}
        description={t('plugin.geo.manual.description')}
      />
      <Card>
        <List
          loading={loading}
          dataSource={checks}
          locale={{ emptyText: <Empty description={t('plugin.geo.audit.empty')} /> }}
          renderItem={(row) => {
            const evidence = Array.isArray(row.evidence)
              ? row.evidence
              : row.evidence
                ? [String(row.evidence)]
                : [];
            const current = verdicts[row.id] || { verdict: '', note: '' };
            return (
              <List.Item>
                <div style={{ width: '100%' }}>
                  <Space style={{ marginBottom: 8 }} wrap>
                    <Tag>{row.id}</Tag>
                    <strong>
                      {t(`plugin.geo.manual.check.${row.id}`, row.title) || row.title}
                    </strong>
                    {renderGeoStatus(row.status, t)}
                  </Space>
                  {row.candidate ? (
                    <div style={{ marginBottom: 6 }}>{row.candidate}</div>
                  ) : null}
                  {evidence.length > 0 ? (
                    <div style={{ color: '#666', marginBottom: 6 }}>
                      {evidence.join('；')}
                    </div>
                  ) : null}
                  <Space wrap>
                    <span>{t('plugin.geo.manual.verdict')}</span>
                    <Radio.Group
                      value={current.verdict}
                      onChange={(e) =>
                        setVerdicts((prev) => ({
                          ...prev,
                          [row.id]: { ...current, verdict: e.target.value },
                        }))
                      }
                    >
                      <Radio value="">{t('plugin.geo.status.unknown')}</Radio>
                      <Radio value="pass">{t('plugin.geo.manual.verdict.pass')}</Radio>
                      <Radio value="fail">{t('plugin.geo.manual.verdict.fail')}</Radio>
                    </Radio.Group>
                    <Input
                      style={{ width: 260 }}
                      placeholder={t('plugin.geo.manual.note')}
                      value={current.note}
                      onChange={(e) =>
                        setVerdicts((prev) => ({
                          ...prev,
                          [row.id]: { ...current, note: e.target.value },
                        }))
                      }
                    />
                  </Space>
                </div>
              </List.Item>
            );
          }}
        />
      </Card>
      <div style={{ marginTop: 16 }}>
        <Button type="primary" loading={saving} onClick={onSave}>
          {t('plugin.geo.manual.save')}
        </Button>
      </div>
    </div>
  );
};

// ===== 就绪度审计 =====

const GeoAuditTab: React.FC<{
  onAction: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });
  const [loadingHistory, setLoadingHistory] = useState<boolean>(false);
  const [loadingReport, setLoadingReport] = useState<boolean>(false);
  const [starting, setStarting] = useState<boolean>(false);
  const [building, setBuilding] = useState<boolean>(false);
  const [progress, setProgress] = useState<any>(null);
  const [reports, setReports] = useState<GeoAuditSummary[]>([]);
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [report, setReport] = useState<GeoAuditReport | null>(null);
  const buildingRef = useRef<boolean>(false);
  const timerRef = useRef<any>(null);

  const loadReport = useCallback(async (id: number) => {
    if (!id) return;
    setLoadingReport(true);
    try {
      const res = await pluginGeoReport(id);
      setReport((res?.data || null) as GeoAuditReport | null);
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.common.loadFailed'));
    } finally {
      setLoadingReport(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const loadHistory = useCallback(async () => {
    setLoadingHistory(true);
    try {
      const res = await pluginGeoAuditReports({ limit: 20 });
      const list = (res?.data || []) as GeoAuditSummary[];
      setReports(list);
      if (list.length > 0) {
        setSelectedId(list[0].id);
        await loadReport(list[0].id);
      } else {
        setSelectedId(null);
        setReport(null);
      }
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.common.loadFailed'));
    } finally {
      setLoadingHistory(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadReport]);

  const poll = useCallback(async () => {
    try {
      const res = await pluginGeoAuditStatus();
      const data = res?.data || {};
      setProgress(data);
      if (data.building) {
        buildingRef.current = true;
        setBuilding(true);
        timerRef.current = setTimeout(poll, 2000);
      } else {
        const was = buildingRef.current;
        buildingRef.current = false;
        setBuilding(false);
        if (was) {
          await loadHistory();
        }
      }
    } catch {
      timerRef.current = setTimeout(poll, 3000);
    }
  }, [loadHistory]);

  useEffect(() => {
    loadHistory();
    poll();
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, [loadHistory, poll]);

  const onStart = async () => {
    setStarting(true);
    try {
      const res = await pluginGeoAudit({});
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.audit.failed'));
        return;
      }
      buildingRef.current = true;
      setBuilding(true);
      if (timerRef.current) clearTimeout(timerRef.current);
      poll();
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.audit.failed'));
    } finally {
      setStarting(false);
    }
  };

  const onSelectReport = (id: number) => {
    if (id === selectedId) return;
    setSelectedId(id);
    loadReport(id);
  };

  const isFailed = (status: number | string, failReason?: string) =>
    String(status) === '-1' || status === 'failed' || !!failReason;

  const historyColumns = [
    {
      title: t('plugin.geo.audit.time'),
      dataIndex: 'created_time',
      width: 170,
      render: (v: number) => formatGeoTimestamp(v),
    },
    {
      title: t('plugin.geo.audit.score'),
      dataIndex: 'score',
      width: 80,
    },
    {
      title: t('plugin.geo.audit.grade'),
      dataIndex: 'grade',
      width: 80,
    },
    {
      title: t('plugin.geo.audit.veto-failed'),
      dataIndex: 'veto_failed',
      width: 110,
      render: (v: number) => v ?? 0,
    },
    {
      title: t('plugin.geo.audit.base-url'),
      dataIndex: 'base_url',
      ellipsis: true,
      render: (v: string) => v || '-',
    },
    {
      title: t('plugin.geo.common.operation'),
      key: 'status',
      width: 110,
      render: (_: any, row: GeoAuditSummary) =>
        isFailed(row.status, row.fail_reason)
          ? renderGeoStatus('fail', t)
          : renderGeoStatus('pass', t),
    },
  ];

  const resultColumns = [
    { title: t('plugin.geo.col.id'), dataIndex: 'id', width: 100 },
    { title: t('plugin.geo.col.title'), dataIndex: 'title' },
    {
      title: t('plugin.geo.col.status'),
      dataIndex: 'status',
      width: 100,
      render: (v: string) => renderGeoStatus(v, t),
    },
    { title: t('plugin.geo.col.score'), dataIndex: 'score', width: 70 },
    {
      title: t('plugin.geo.col.evidence'),
      dataIndex: 'evidence',
      ellipsis: true,
      render: (v: string[] | string) =>
        Array.isArray(v) ? v.join('；') : v || '-',
    },
    {
      title: t('plugin.geo.col.suggestion'),
      dataIndex: 'suggestion',
      ellipsis: true,
    },
    {
      title: t('plugin.geo.common.operation'),
      width: 140,
      render: (_: any, row: GeoAuditCheck) => {
        const actionable = !['pass', 'skip', 'n/a'].includes(row.status);
        return actionable ? (
          <Button
            size="small"
            type="link"
            onClick={() => {
              const evidence = Array.isArray(row.evidence)
                ? row.evidence
                : row.evidence
                  ? [String(row.evidence)]
                  : [];
              props.onAction({
                source_type: 'audit',
                audit_id: report?.id || 0,
                check_id: String(row.id || ''),
                title: (row.title || '').slice(0, 255),
                detail: [...evidence, row.suggestion || '']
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

  const checks: GeoAuditCheck[] = report?.results || [];

  return (
    <div className="mt-normal">
      <Space style={{ marginBottom: 12 }} wrap>
        <Button
          type="primary"
          loading={starting || building}
          onClick={onStart}
        >
          {building
            ? t('plugin.geo.audit.preparing')
            : t('plugin.geo.audit.start')}
        </Button>
        <span style={{ color: '#888' }}>{t('plugin.geo.audit.hint')}</span>
      </Space>
      {building ? (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message={t('plugin.geo.audit.preparing')}
          description={`${progress?.stage || ''} ${progress?.percent || 0}%`}
        />
      ) : null}

      <Card
        size="small"
        title={t('plugin.geo.audit.history')}
        style={{ marginBottom: 12 }}
      >
        <Table
          size="small"
          loading={loadingHistory}
          rowKey="id"
          dataSource={reports}
          columns={historyColumns as any}
          pagination={false}
          scroll={{ x: 760 }}
          locale={{
            emptyText: <Empty description={t('plugin.geo.audit.empty')} />,
          }}
          rowClassName={(row: GeoAuditSummary) =>
            row.id === selectedId ? 'ant-table-row-selected' : ''
          }
          onRow={(row: GeoAuditSummary) => ({
            onClick: () => onSelectReport(row.id),
            style: { cursor: 'pointer' },
          })}
        />
      </Card>

      {report ? (
        <Card
          size="small"
          loading={loadingReport}
          title={`${t('plugin.geo.audit.results')} #${report.id}`}
        >
          {isFailed(report.status, report.fail_reason) ? (
            <Alert
              type="error"
              showIcon
              style={{ marginBottom: 12 }}
              message={t('plugin.geo.audit.fail-title')}
              description={report.fail_reason || '-'}
            />
          ) : null}
          <Descriptions size="small" column={3} style={{ marginBottom: 16 }}>
            <Descriptions.Item label={t('plugin.geo.audit.score')}>
              {report.score}
            </Descriptions.Item>
            <Descriptions.Item label={t('plugin.geo.audit.grade')}>
              {report.grade}
            </Descriptions.Item>
            <Descriptions.Item label={t('plugin.geo.audit.time')}>
              {formatGeoTimestamp(report.created_time)}
            </Descriptions.Item>
            <Descriptions.Item label={t('plugin.geo.audit.veto-failed')}>
              {report.veto_failed ?? 0}
            </Descriptions.Item>
            <Descriptions.Item label={t('plugin.geo.audit.check-version')}>
              {report.check_version || '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('plugin.geo.audit.duration')}>
              {report.duration_ms != null ? `${report.duration_ms} ms` : '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('plugin.geo.audit.base-url')}>
              {report.base_url || '-'}
            </Descriptions.Item>
          </Descriptions>
          <Table
            size="small"
            rowKey="id"
            dataSource={checks}
            columns={resultColumns as any}
            pagination={false}
          />
        </Card>
      ) : null}
    </div>
  );
};

const GeoPage: React.FC<{ deepLinkTab?: string }> = (props) => (
  <VipGate tip={<FormattedMessage id="plugin.geo.vip-tip" />}>
    <GeoContent {...props} />
  </VipGate>
);

export default GeoPage;
