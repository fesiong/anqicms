import NewContainer from '@/components/NewContainer';
import {
  pluginApplyGeoSeed,
  pluginGeoAudit,
  pluginGeoAuditLatest,
  pluginGeoAuditStatus,
  pluginGetGeoSeed,
  pluginGetGeoSetting,
  pluginSaveGeoSetting,
} from '@/services';
import {
  ProForm,
  ProFormInstance,
  ProFormList,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { FormattedMessage, useIntl, useSearchParams } from '@umijs/max';
import {
  Alert,
  Badge,
  Button,
  Card,
  Col,
  Descriptions,
  Divider,
  message,
  Progress,
  Radio,
  Row,
  Space,
  Table,
  Tabs,
  Tag,
} from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';

let pollingTimer: any = null;

// 迁移候选的三个来源，顺序即表格里单选按钮的顺序。
const geoSeedSources = ['system', 'contact', 'json_ld'];

// 人工判读的四项：机器只给候选，必须人来确认。
const manualCheckIds = ['G-12', 'G-19', 'G-22', 'G-24'];

const gradeColor = (grade: string) => {
  switch (grade) {
    case 'A':
      return 'green';
    case 'B':
      return 'blue';
    case 'C':
      return 'orange';
    case 'D':
      return 'gold';
    default:
      return 'red';
  }
};

const statusColor = (status: string) => {
  switch (status) {
    case 'pass':
      return 'green';
    case 'partial':
      return 'orange';
    case 'fail':
      return 'red';
    default:
      return 'default';
  }
};

const PluginGeo: React.FC<any> = () => {
  const settingFormRef = useRef<ProFormInstance>();
  const manualFormRef = useRef<ProFormInstance>();
  const [setting, setSetting] = useState<any>({});
  const [fetched, setFetched] = useState<boolean>(false);
  const [seed, setSeed] = useState<any>(null);
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [auditStatus, setAuditStatus] = useState<any>(null);
  const [report, setReport] = useState<any>(null);
  const [auditing, setAuditing] = useState<boolean>(false);
  const [newKey, setNewKey] = useState<string>('');
  const intl = useIntl();

  // 建站向导通过 ?tab=setting / ?tab=audit 直接落到实体配置或审计页签。
  // 只在挂载时取一次 query，之后用户手动切换 tab 不受 URL 干扰（与 setting/ai.tsx 一致）。
  const [searchParams] = useSearchParams();
  const requestedTab = searchParams.get('tab');
  const deepLinkTab = ['seed', 'setting', 'manual', 'audit'].includes(
    requestedTab || '',
  )
    ? requestedTab
    : 'seed';
  const [activeTab, setActiveTab] = useState<string>(deepLinkTab as string);

  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  // 结论文案：报告里存的是 pass/partial/fail，展示必须走三语。
  const statusText = (status: string) => {
    switch (status) {
      case 'pass':
        return t('plugin.geo.status.pass');
      case 'partial':
        return t('plugin.geo.status.partial');
      case 'fail':
        return t('plugin.geo.status.fail');
      default:
        return t('plugin.geo.status.unknown');
    }
  };

  // 检查项标题存在后端目录里（中文），前端按编号覆盖；缺失时回落后端文案，
  // 这样新增检查项在前端补 key 之前也不会显示原始 id。
  const checkTitle = (id: string, fallback?: string) =>
    intl.formatMessage({
      id: `plugin.geo.check.${id}`,
      defaultMessage: fallback || id,
    });

  // 维度名同理：后端返回 key + 中文名，前端按 key 覆盖。
  const dimensionName = (key: string, fallback?: string) =>
    intl.formatMessage({
      id: `plugin.geo.dimension.${key}`,
      defaultMessage: fallback || key,
    });

  const getSetting = async () => {
    const res = await pluginGetGeoSetting();
    setSetting(res.data || {});
    setFetched(true);
  };

  const onTabChange = (key: string) => {
    getSetting().then(() => {
      setNewKey(key);
    });
  };

  // 迁移候选：三份旧配置对同一字段的各自主张。默认勾推荐项，管理员可以改。
  const getSeed = async () => {
    const res = await pluginGetGeoSeed();
    const data = res.data || {};
    setSeed(data);
    const init: Record<string, string> = {};
    (data.fields || []).forEach((f: any) => {
      if (f.recommended_source) {
        init[f.field] = f.recommended_source;
      }
    });
    setChoices(init);
  };

  const applySeed = async () => {
    const res = await pluginApplyGeoSeed({ choices });
    const skipped = res.data?.skipped || [];
    if (skipped.length > 0) {
      message.warning(
        intl.formatMessage(
          { id: 'plugin.geo.seed.skipped' },
          { fields: skipped.join(', ') },
        ),
      );
    } else {
      message.success(res.msg);
    }
    getSeed();
    getSetting();
  };

  const getLatest = async () => {
    const res = await pluginGeoAuditLatest();
    setReport(res.data || null);
  };

  useEffect(() => {
    getSetting();
    getSeed();
    getLatest();
    return () => {
      if (pollingTimer) {
        clearInterval(pollingTimer);
        pollingTimer = null;
      }
    };
  }, []);

  const syncStatus = async () => {
    const res = await pluginGeoAuditStatus();
    const data = res.data || {};
    setAuditStatus(data);
    if (data.status === 2 || data.status === -1) {
      if (pollingTimer) {
        clearInterval(pollingTimer);
        pollingTimer = null;
      }
      setAuditing(false);
      if (data.status === 2) {
        message.success(t('plugin.geo.audit.done'));
        getLatest();
      } else {
        message.error(data.msg || t('plugin.geo.audit.failed'));
      }
    }
  };

  const startAudit = async () => {
    const res = await pluginGeoAudit({});
    message.info(res.msg);
    setAuditing(true);
    if (pollingTimer) {
      clearInterval(pollingTimer);
    }
    pollingTimer = setInterval(syncStatus, 2000);
    syncStatus();
  };

  const onSaveSetting = async (values: any) => {
    // 实体字段多、分块展示：整包提交，避免未显示的块被当成「清空」。
    const res = await pluginSaveGeoSetting(values);
    message.success(res.msg);
    getSetting();
  };

  const onSaveManual = async (values: any) => {
    const manual: any = {};
    Object.keys(values.manual || {}).forEach((id) => {
      const item = values.manual[id] || {};
      if (!item.verdict) {
        return;
      }
      manual[id] = {
        verdict: item.verdict,
        note: item.note || '',
      };
    });
    // 只传 manual：其余字段保持库里现值（后端是部分更新语义）。
    const res = await pluginSaveGeoSetting({ manual });
    message.success(res.msg);
    getSetting();
  };

  // 迁移字段名走后端 json 字段名，标签按 plugin.geo.seed.field.<field> 取；
  // 缺 key 时直接显示字段名，不会白屏。
  const seedLabel = (field: string) =>
    intl.formatMessage({
      id: `plugin.geo.seed.field.${field}`,
      defaultMessage: field,
    });

  const seedCell = (v?: string) => (v && v !== '' ? v : '—');

  const seedColumns = [
    {
      title: t('plugin.geo.seed.col.field'),
      dataIndex: 'field',
      width: 170,
      render: (v: string) => seedLabel(v),
    },
    {
      title: t('plugin.geo.seed.col.system'),
      width: 190,
      render: (_: any, row: any) => seedCell(row.sources?.system),
    },
    {
      title: t('plugin.geo.seed.col.contact'),
      width: 190,
      render: (_: any, row: any) => seedCell(row.sources?.contact),
    },
    {
      title: t('plugin.geo.seed.col.jsonld'),
      width: 190,
      render: (_: any, row: any) => seedCell(row.sources?.json_ld),
    },
    {
      title: t('plugin.geo.seed.col.current'),
      width: 170,
      render: (_: any, row: any) => seedCell(row.current),
    },
    {
      title: t('plugin.geo.seed.col.choose'),
      render: (_: any, row: any) => (
        <Radio.Group
          value={choices[row.field]}
          onChange={(e) =>
            setChoices({ ...choices, [row.field]: e.target.value })
          }
        >
          {geoSeedSources.map((src) => (
            <Radio key={src} value={src} disabled={!row.sources?.[src]}>
              {t(`plugin.geo.seed.source.${src}`)}
            </Radio>
          ))}
        </Radio.Group>
      ),
    },
  ];

  const resultColumns = [
    { title: t('plugin.geo.col.id'), dataIndex: 'id', width: 70 },
    {
      title: t('plugin.geo.col.title'),
      dataIndex: 'title',
      render: (v: string, row: any) => checkTitle(row.id, v),
    },
    {
      title: t('plugin.geo.col.status'),
      dataIndex: 'status',
      width: 100,
      render: (v: string) => <Tag color={statusColor(v)}>{statusText(v)}</Tag>,
    },
    {
      title: t('plugin.geo.col.score'),
      width: 90,
      render: (_: any, row: any) => `${row.score} / ${row.weight}`,
    },
    {
      title: t('plugin.geo.col.evidence'),
      dataIndex: 'evidence',
      render: (v: string[]) => (
        <div>
          {(v || []).map((item: string, idx: number) => (
            <div key={idx} style={{ fontSize: 12, color: '#666' }}>
              {item}
            </div>
          ))}
        </div>
      ),
    },
    {
      title: t('plugin.geo.col.suggestion'),
      dataIndex: 'suggestion',
      width: 260,
      render: (v: string) => <span style={{ fontSize: 12 }}>{v}</span>,
    },
  ];

  return (
    <NewContainer onTabChange={(key) => onTabChange(key)}>
      <Card
        key={newKey}
        activeTabKey={activeTab}
        onTabChange={setActiveTab}
        tabList={[
          {
            key: 'seed',
            label: t('plugin.geo.tab.seed'),
            children: (
              <div className='mt-normal mb-normal'>
                <Alert
                  type="info"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message={t('plugin.geo.seed.intro')}
                  description={
                    seed?.resolved
                      ? t('plugin.geo.seed.resolved', {
                          time: seed.resolved_at
                            ? dayjs(seed.resolved_at * 1000).format(
                                'YYYY-MM-DD HH:mm',
                              )
                            : '-',
                        })
                      : t('plugin.geo.seed.hint')
                  }
                />
                <Table
                  rowKey="field"
                  size="small"
                  pagination={false}
                  dataSource={seed?.fields || []}
                  columns={seedColumns as any}
                />
                <Space style={{ marginTop: 16 }}>
                  <Button type="primary" onClick={applySeed}>
                    {t('plugin.geo.seed.apply')}
                  </Button>
                  <span style={{ color: '#888' }}>
                    {t('plugin.geo.seed.warning')}
                  </span>
                </Space>
              </div>
            ),
          },
          {
            key: 'setting',
            label: t('plugin.geo.tab.setting'),
            children: fetched ? (
              <div className='mt-normal mb-normal'>
                <Alert
                  type="info"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message={t('plugin.geo.setting.source.title')}
                  description={t('plugin.geo.setting.source.description')}
                />
                <ProForm
                  formRef={settingFormRef}
                  initialValues={setting}
                  onFinish={onSaveSetting}
                  submitter={{
                    searchConfig: { submitText: t('plugin.geo.setting.save') },
                  }}
                >
                  <ProFormRadio.Group
                    name="open"
                    label={t('plugin.geo.setting.open')}
                    options={[
                      { label: t('plugin.geo.setting.open.on'), value: true },
                      { label: t('plugin.geo.setting.open.off'), value: false },
                    ]}
                  />
                  <Divider orientation="left">
                    {t('plugin.geo.setting.section.identity')}
                  </Divider>
                  <Row gutter={16}>
                    <Col span={8}>
                      <ProFormSelect
                        name="entity_type"
                        label={t('plugin.geo.setting.entity-type')}
                        options={[
                          {
                            label: t('plugin.geo.setting.entity-type.organization'),
                            value: 'Organization',
                          },
                          {
                            label: t('plugin.geo.setting.entity-type.person'),
                            value: 'Person',
                          },
                        ]}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="name"
                        label={t('plugin.geo.setting.name')}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="legal_name"
                        label={t('plugin.geo.setting.legal-name')}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="unified_social_credit_code"
                        label={t('plugin.geo.setting.credit-code')}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="founding_date"
                        label={t('plugin.geo.setting.founding-date')}
                        placeholder="2020-01-01"
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="url"
                        label={t('plugin.geo.setting.url')}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="logo"
                        label={t('plugin.geo.setting.logo')}
                      />
                    </Col>
                    <Col span={16}>
                      <ProFormSelect
                        name="area_served"
                        label={t('plugin.geo.setting.area-served')}
                        fieldProps={{ mode: 'tags' }}
                        placeholder={t(
                          'plugin.geo.setting.area-served.placeholder',
                        )}
                      />
                    </Col>
                    <Col span={24}>
                      <ProFormTextArea
                        name="description"
                        label={t('plugin.geo.setting.description')}
                        maxLength={300}
                      />
                    </Col>
                  </Row>

                  <Divider orientation="left">
                    {t('plugin.geo.setting.section.contact')}
                  </Divider>
                  <Row gutter={16}>
                    <Col span={8}>
                      <ProFormText
                        name="telephone"
                        label={t('plugin.geo.setting.telephone')}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="email"
                        label={t('plugin.geo.setting.email')}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="postal_code"
                        label={t('plugin.geo.setting.postal-code')}
                      />
                    </Col>
                    <Col span={12}>
                      <ProFormText
                        name="street_address"
                        label={t('plugin.geo.setting.street-address')}
                      />
                    </Col>
                    <Col span={4}>
                      <ProFormText
                        name="address_locality"
                        label={t('plugin.geo.setting.address-locality')}
                      />
                    </Col>
                    <Col span={4}>
                      <ProFormText
                        name="address_region"
                        label={t('plugin.geo.setting.address-region')}
                      />
                    </Col>
                    <Col span={4}>
                      <ProFormText
                        name="address_country"
                        label={t('plugin.geo.setting.address-country')}
                      />
                    </Col>
                    <Col span={6}>
                      <ProFormText
                        name="geo_latitude"
                        label={t('plugin.geo.setting.latitude')}
                      />
                    </Col>
                    <Col span={6}>
                      <ProFormText
                        name="geo_longitude"
                        label={t('plugin.geo.setting.longitude')}
                      />
                    </Col>
                  </Row>

                  <Divider orientation="left">
                    {t('plugin.geo.setting.section.credentials')}
                  </Divider>
                  <ProFormList
                    name="credentials"
                    creatorButtonProps={{
                      creatorButtonText: t(
                        'plugin.geo.setting.credentials.add',
                      ),
                    }}
                  >
                    <Row gutter={12}>
                      <Col span={8}>
                        <ProFormText
                          name="name"
                          label={t('plugin.geo.setting.credentials.name')}
                        />
                      </Col>
                      <Col span={6}>
                        <ProFormText
                          name="issuer"
                          label={t('plugin.geo.setting.credentials.issuer')}
                        />
                      </Col>
                      <Col span={5}>
                        <ProFormText
                          name="number"
                          label={t('plugin.geo.setting.credentials.number')}
                        />
                      </Col>
                      <Col span={5}>
                        <ProFormText
                          name="date"
                          label={t('plugin.geo.setting.credentials.date')}
                        />
                      </Col>
                    </Row>
                  </ProFormList>

                  <Divider orientation="left">
                    {t('plugin.geo.setting.section.same-as')}
                  </Divider>
                  <ProFormList
                    name="same_as"
                    creatorButtonProps={{
                      creatorButtonText: t('plugin.geo.setting.same-as.add'),
                    }}
                  >
                    <Row gutter={12}>
                      <Col span={6}>
                        <ProFormSelect
                          name="type"
                          label={t('plugin.geo.setting.same-as.type')}
                          options={[
                            {
                              label: t('plugin.geo.setting.same-as.type.baike'),
                              value: 'baike',
                            },
                            {
                              label: t('plugin.geo.setting.same-as.type.map'),
                              value: 'map',
                            },
                            {
                              label: t(
                                'plugin.geo.setting.same-as.type.business',
                              ),
                              value: 'business',
                            },
                            {
                              label: t('plugin.geo.setting.same-as.type.wechat'),
                              value: 'wechat',
                            },
                            {
                              label: t('plugin.geo.setting.same-as.type.github'),
                              value: 'github',
                            },
                            {
                              label: t('plugin.geo.setting.same-as.type.other'),
                              value: 'other',
                            },
                          ]}
                        />
                      </Col>
                      <Col span={18}>
                        <ProFormText
                          name="url"
                          label={t('plugin.geo.setting.same-as.url')}
                        />
                      </Col>
                    </Row>
                  </ProFormList>

                  <Divider orientation="left">
                    {t('plugin.geo.setting.section.phrases')}
                  </Divider>
                  <Row gutter={16}>
                    <Col span={12}>
                      <ProFormSelect
                        name="required_phrases"
                        label={t('plugin.geo.setting.required-phrases')}
                        fieldProps={{ mode: 'tags' }}
                        extra={t(
                          'plugin.geo.setting.required-phrases.extra',
                        )}
                      />
                    </Col>
                    <Col span={12}>
                      <ProFormSelect
                        name="geo_banned_phrases"
                        label={t('plugin.geo.setting.banned-phrases')}
                        fieldProps={{ mode: 'tags' }}
                        extra={t(
                          'plugin.geo.setting.banned-phrases.extra',
                        )}
                      />
                    </Col>
                  </Row>
                </ProForm>
              </div>
            ) : null,
          },
          {
            key: 'manual',
            label: t('plugin.geo.tab.manual'),
            children: (
              <div className='mt-normal mb-normal'>
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message={t('plugin.geo.manual.warning')}
                  description={t('plugin.geo.manual.description')}
                />
                <ProForm
                  formRef={manualFormRef}
                  initialValues={setting}
                  onFinish={onSaveManual}
                  submitter={{
                    searchConfig: { submitText: t('plugin.geo.manual.save') },
                  }}
                >
                  {manualCheckIds.map((id) => (
                    <Card
                      key={id}
                      size="small"
                      style={{ marginBottom: 12 }}
                      title={`${checkTitle(id)}`}
                    >
                      <ProFormRadio.Group
                        name={['manual', id, 'verdict']}
                        label={t('plugin.geo.manual.verdict')}
                        options={[
                          {
                            label: t('plugin.geo.manual.verdict.pass'),
                            value: 'pass',
                          },
                          {
                            label: t('plugin.geo.manual.verdict.fail'),
                            value: 'fail',
                          },
                        ]}
                      />
                      <ProFormTextArea
                        name={['manual', id, 'note']}
                        label={t('plugin.geo.manual.note')}
                        maxLength={300}
                      />
                    </Card>
                  ))}
                </ProForm>
              </div>
            ),
          },
          {
            key: 'audit',
            label: t('plugin.geo.tab.audit'),
            children: (
              <div className='mt-normal mb-normal'>
                <Space style={{ marginBottom: 16 }}>
                  <Button type="primary" loading={auditing} onClick={startAudit}>
                    {t('plugin.geo.audit.start')}
                  </Button>
                  <span style={{ color: '#888' }}>
                    {t('plugin.geo.audit.hint')}
                  </span>
                </Space>

                {auditing && auditStatus ? (
                  <div style={{ marginBottom: 16 }}>
                    <Progress percent={auditStatus.percent || 0} />
                    <span style={{ color: '#888' }}>
                      {auditStatus.stage || t('plugin.geo.audit.preparing')}
                      {auditStatus.total > 0
                        ? `（${auditStatus.current}/${auditStatus.total}）`
                        : ''}
                    </span>
                  </div>
                ) : null}

                {report ? (
                  <>
                    <Descriptions bordered size="small" column={4}>
                      <Descriptions.Item label={t('plugin.geo.audit.score')}>
                        <span style={{ fontSize: 20 }}>{report.score}</span>
                      </Descriptions.Item>
                      <Descriptions.Item label={t('plugin.geo.audit.grade')}>
                        <Tag color={gradeColor(report.grade)}>
                          {report.grade}
                        </Tag>
                      </Descriptions.Item>
                      <Descriptions.Item
                        label={t('plugin.geo.audit.veto-failed')}
                      >
                        {report.veto_failed}
                      </Descriptions.Item>
                      <Descriptions.Item label={t('plugin.geo.audit.duration')}>
                        {Math.round((report.duration_ms || 0) / 100) / 10}s
                      </Descriptions.Item>
                      <Descriptions.Item
                        label={t('plugin.geo.audit.check-version')}
                      >
                        {report.check_version}
                      </Descriptions.Item>
                      <Descriptions.Item
                        label={t('plugin.geo.audit.base-url')}
                        span={2}
                      >
                        {report.base_url}
                      </Descriptions.Item>
                      <Descriptions.Item label={t('plugin.geo.audit.time')}>
                        {report.created_time
                          ? dayjs(report.created_time * 1000).format(
                              'YYYY-MM-DD HH:mm',
                            )
                          : '-'}
                      </Descriptions.Item>
                    </Descriptions>

                    {report.status === -1 ? (
                      <Alert
                        style={{ marginTop: 12 }}
                        type="error"
                        message={t('plugin.geo.audit.fail-title')}
                        description={report.fail_reason}
                      />
                    ) : null}

                    <Divider orientation="left">
                      {t('plugin.geo.audit.dimensions')}
                    </Divider>
                    <Row gutter={16}>
                      {(report.dimensions || []).map((dim: any) => (
                        <Col span={8} key={dim.key} style={{ marginBottom: 12 }}>
                          <Card size="small">
                            <Space>
                              <Badge
                                status={
                                  dim.score >= 80
                                    ? 'success'
                                    : dim.score >= 60
                                    ? 'warning'
                                    : 'error'
                                }
                              />
                              <b>{dimensionName(dim.key, dim.name)}</b>
                              <span>{dim.score}</span>
                            </Space>
                            <Progress
                              percent={dim.score}
                              size="small"
                              showInfo={false}
                            />
                            <div style={{ fontSize: 12, color: '#888' }}>
                              {t('plugin.geo.audit.dimension.counts', {
                                pass: dim.pass,
                                partial: dim.partial,
                                fail: dim.fail,
                                unknown: dim.unknown,
                              })}
                            </div>
                          </Card>
                        </Col>
                      ))}
                    </Row>

                    <Divider orientation="left">
                      {t('plugin.geo.audit.results')}
                    </Divider>
                    <Table
                      rowKey="id"
                      size="small"
                      pagination={false}
                      dataSource={report.results || []}
                      columns={resultColumns as any}
                    />

                    <Divider orientation="left">
                      {t('plugin.geo.audit.samples')}
                    </Divider>
                    <Table
                      rowKey="url"
                      size="small"
                      pagination={{ pageSize: 10 }}
                      dataSource={report.samples?.list || []}
                      columns={[
                        { title: 'URL', dataIndex: 'url' },
                        {
                          title: t('plugin.geo.audit.sample.kind'),
                          dataIndex: 'kind',
                          width: 100,
                        },
                        {
                          title: t('plugin.geo.audit.sample.status'),
                          dataIndex: 'status',
                          width: 90,
                        },
                      ]}
                    />
                    {(report.samples?.warnings || []).length > 0 ? (
                      <Alert
                        style={{ marginTop: 12 }}
                        type="warning"
                        message={t('plugin.geo.audit.samples.warning')}
                        description={
                          <ul style={{ margin: 0, paddingLeft: 18 }}>
                            {report.samples.warnings.map(
                              (w: string, idx: number) => (
                                <li key={idx}>{w}</li>
                              ),
                            )}
                          </ul>
                        }
                      />
                    ) : null}
                  </>
                ) : (
                  <Alert
                    type="info"
                    message={
                      <FormattedMessage
                        id="plugin.geo.audit.empty"
                        defaultMessage="No audit report yet."
                      />
                    }
                  />
                )}
              </div>
            ),
          },
        ]}
      >
      </Card>
    </NewContainer>
  );
};

export default PluginGeo;
