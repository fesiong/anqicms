import NewContainer from '@/components/NewContainer';
import VipGate from '@/components/vipModal/VipGate';
import {
  getConversionAttribution,
  getConversionConsent,
  getConversionPostback,
  getConversionSetting,
  getConversionSummary,
  markConversionLead,
  retryConversionPostback,
  saveConversionSetting,
} from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  DatePicker,
  Divider,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Space,
  Statistic,
  Switch,
  Table,
  Tabs,
  Tag,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import { displayDash } from './runtimeHelpers';

const PLATFORMS = [
  'google',
  'meta',
  'tiktok',
  'microsoft',
  'linkedin',
  'baidu',
  'ocean',
  'tencent',
];

const STATUS_COLORS: Record<string, string> = {
  success: 'green',
  sent: 'green',
  pending: 'blue',
  hold: 'orange',
  sending: 'cyan',
  dead: 'red',
  failed: 'red',
  cancelled: 'default',
  skipped: 'default',
  disqualified: 'red',
  qualified: 'green',
};

const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

type SettingPayload = {
  open: boolean;
  attribution_model: string;
  attribution_window_days: number;
  require_ad_consent: boolean;
  postback_enabled: boolean;
  postback_batch_size: number;
  postback_max_attempts: number;
  currency: string;
  platforms?: Record<string, any>;
};

type SummaryData = {
  leads: number;
  qualified_leads: number;
  disqualified_leads: number;
  leads_with_click_id: number;
  lead_click_id_rate: number;
  orders: number;
  orders_with_click_id: number;
  attributions: number;
  postbacks_total: number;
  postbacks_success: number;
  postbacks_pending: number;
  postbacks_dead: number;
  platforms?: Array<Record<string, any>>;
};

function platformExtraText(extra?: Record<string, string>): string {
  if (!extra || Object.keys(extra).length === 0) {
    return '';
  }
  return JSON.stringify(extra, null, 2);
}

function parseExtraText(text?: string): Record<string, string> | null {
  const raw = String(text || '').trim();
  if (!raw) {
    return {};
  }
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return null;
    }
    const out: Record<string, string> = {};
    Object.entries(parsed).forEach(([k, v]) => {
      if (k && v !== null && v !== undefined) {
        out[k] = String(v);
      }
    });
    return out;
  } catch (e) {
    return null;
  }
}

const StatisticAttributionContent: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [activeTab, setActiveTab] = useState('setting');
  const [visitedTabs, setVisitedTabs] = useState<string[]>(['setting']);
  const [form] = Form.useForm();
  const [saving, setSaving] = useState(false);
  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [summary, setSummary] = useState<SummaryData | null>(null);
  const [attributions, setAttributions] = useState<any[]>([]);
  const [attrTotal, setAttrTotal] = useState(0);
  const [attrLoading, setAttrLoading] = useState(false);
  const [attrFilters, setAttrFilters] = useState<Record<string, any>>({});
  const [postbacks, setPostbacks] = useState<any[]>([]);
  const [postbackTotal, setPostbackTotal] = useState(0);
  const [postbackLoading, setPostbackLoading] = useState(false);
  const [postbackFilters, setPostbackFilters] = useState<Record<string, any>>({});
  const [consents, setConsents] = useState<any[]>([]);
  const [consentTotal, setConsentTotal] = useState(0);
  const [consentLoading, setConsentLoading] = useState(false);
  const [consentState, setConsentState] = useState<string>('');
  const [markTarget, setMarkTarget] = useState<any | null>(null);
  const [markForm] = Form.useForm();

  const rangeQuery = useCallback(
    () => ({
      start_date: range[0].format('YYYY-MM-DD'),
      end_date: range[1].format('YYYY-MM-DD'),
    }),
    [range],
  );

  const loadSetting = useCallback(async () => {
    const res = await getConversionSetting();
    if (res?.code === 0 && res?.data) {
      const data = res.data as SettingPayload;
      const platforms: Record<string, any> = {};
      PLATFORMS.forEach((p) => {
        const pc = data.platforms?.[p] || {};
        platforms[p] = {
          ...pc,
          extra_text: platformExtraText(pc.extra),
        };
      });
      form.setFieldsValue({ ...data, platforms });
    }
  }, [form]);

  const loadSummary = useCallback(async () => {
    const res = await getConversionSummary(rangeQuery());
    if (res?.code === 0) {
      setSummary((res.data as SummaryData) || null);
    }
  }, [rangeQuery]);

  const loadAttributions = useCallback(async () => {
    setAttrLoading(true);
    try {
      const res = await getConversionAttribution({
        ...rangeQuery(),
        ...attrFilters,
      });
      if (res?.code === 0) {
        setAttributions(Array.isArray(res.data) ? res.data : []);
        setAttrTotal(Number(res.total || 0));
      }
    } finally {
      setAttrLoading(false);
    }
  }, [attrFilters, rangeQuery]);

  const loadPostbacks = useCallback(async () => {
    setPostbackLoading(true);
    try {
      const res = await getConversionPostback(postbackFilters);
      if (res?.code === 0) {
        setPostbacks(Array.isArray(res.data) ? res.data : []);
        setPostbackTotal(Number(res.total || 0));
      }
    } finally {
      setPostbackLoading(false);
    }
  }, [postbackFilters]);

  const loadConsents = useCallback(async () => {
    setConsentLoading(true);
    try {
      const res = await getConversionConsent({ state: consentState });
      if (res?.code === 0) {
        setConsents(Array.isArray(res.data) ? res.data : []);
        setConsentTotal(Number(res.total || 0));
      }
    } finally {
      setConsentLoading(false);
    }
  }, [consentState]);

  useEffect(() => {
    void loadSetting();
  }, [loadSetting]);

  useEffect(() => {
    void loadSummary();
    void loadAttributions();
  }, [loadSummary, loadAttributions]);

  useEffect(() => {
    if (visitedTabs.includes('postback')) {
      void loadPostbacks();
    }
  }, [visitedTabs, loadPostbacks]);

  useEffect(() => {
    if (visitedTabs.includes('consent')) {
      void loadConsents();
    }
  }, [visitedTabs, loadConsents]);

  const handleSaveSetting = async () => {
    let values: any;
    try {
      values = await form.validateFields();
    } catch (e) {
      return;
    }
    const platforms: Record<string, any> = {};
    for (const p of PLATFORMS) {
      const pc = values?.platforms?.[p] || {};
      const extra = parseExtraText(pc.extra_text);
      if (extra === null) {
        message.error(t('menu.statistic.attribution', '转化归因') + ': ' + p + ' extra JSON 格式错误');
        return;
      }
      platforms[p] = {
        enabled: !!pc.enabled,
        account_id: pc.account_id || '',
        token: pc.token || '',
        endpoint: pc.endpoint || '',
        extra,
      };
    }
    setSaving(true);
    try {
      const res = await saveConversionSetting({ ...values, platforms });
      if (res?.code === 0) {
        message.success(res.msg || '保存成功');
        await loadSetting();
      } else {
        message.error(res?.msg || '保存失败');
      }
    } finally {
      setSaving(false);
    }
  };

  const handleRetry = async (id: number) => {
    const res = await retryConversionPostback({ id });
    if (res?.code === 0) {
      message.success(res.msg || '已重新入队');
      await loadPostbacks();
      await loadSummary();
    } else {
      message.error(res?.msg || '重试失败');
    }
  };

  const handleMarkSubmit = async () => {
    if (!markTarget) return;
    const values = await markForm.validateFields();
    const res = await markConversionLead({
      id: markTarget.lead_id,
      stage: values.stage,
      reason: values.reason || '',
    });
    if (res?.code === 0) {
      message.success(res.msg || '保存成功');
      setMarkTarget(null);
      await loadAttributions();
      await loadSummary();
    } else {
      message.error(res?.msg || '保存失败');
    }
  };

  const tag = (status?: string) => (
    <Tag color={STATUS_COLORS[String(status || '')] || 'default'}>
      {displayDash(status)}
    </Tag>
  );

  const attrColumns = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    { title: '事件', dataIndex: 'conversion_name', width: 170 },
    { title: '线索', dataIndex: 'lead_id', width: 80 },
    { title: '订单', dataIndex: 'order_id', width: 80 },
    { title: '平台', dataIndex: 'platform', width: 110, render: displayDash },
    { title: 'Click ID', dataIndex: 'click_id', width: 180, render: displayDash },
    { title: '状态', dataIndex: 'reconciled_status', width: 120, render: tag },
    {
      title: '时间',
      dataIndex: 'event_at',
      width: 160,
      render: (v: number) => (v ? dayjs.unix(v).format('YYYY-MM-DD HH:mm') : '-'),
    },
    {
      title: '操作',
      width: 120,
      render: (_: any, row: any) =>
        row.lead_id ? (
          <Button
            size="small"
            type="link"
            onClick={() => {
              setMarkTarget(row);
              markForm.setFieldsValue({ stage: 'qualified', reason: '' });
            }}
          >
            标记线索
          </Button>
        ) : null,
    },
  ];

  const postbackColumns = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    { title: '平台', dataIndex: 'platform', width: 110 },
    { title: '事件名', dataIndex: 'event_name', width: 160 },
    { title: 'Event ID', dataIndex: 'event_id', width: 210, render: displayDash },
    { title: '状态', dataIndex: 'status', width: 110, render: tag },
    { title: '尝试', dataIndex: 'attempt_count', width: 70 },
    { title: 'HTTP', dataIndex: 'response_code', width: 80, render: displayDash },
    { title: '错误', dataIndex: 'last_error', width: 200, render: displayDash },
    {
      title: '更新时间',
      dataIndex: 'updated_time',
      width: 160,
      render: (v: number) => (v ? dayjs.unix(v).format('YYYY-MM-DD HH:mm') : '-'),
    },
    {
      title: '操作',
      width: 90,
      render: (_: any, row: any) =>
        row.status === 'dead' || row.status === 'skipped' ? (
          <Button size="small" type="link" onClick={() => void handleRetry(row.id)}>
            重试
          </Button>
        ) : null,
    },
  ];

  const consentColumns = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    { title: '访客哈希', dataIndex: 'visitor_hash', width: 220, render: displayDash },
    { title: '会话', dataIndex: 'session_id', width: 160, render: displayDash },
    { title: '状态', dataIndex: 'consent_state', width: 110, render: tag },
    { title: '地区', dataIndex: 'region', width: 100, render: displayDash },
    { title: 'GPC', dataIndex: 'gpc_signal', width: 70 },
    {
      title: '时间',
      dataIndex: 'consent_at',
      width: 160,
      render: (v: number) => (v ? dayjs.unix(v).format('YYYY-MM-DD HH:mm') : '-'),
    },
  ];

  const onTabChange = (key: string) => {
    setActiveTab(key);
    setVisitedTabs((prev) => (prev.includes(key) ? prev : [...prev, key]));
  };

  return (
    <NewContainer>
      <Card
        title={t('menu.statistic.attribution', '转化归因')}
        extra={
          <Space>
            <DatePicker.RangePicker
              value={range}
              onChange={(v) => {
                if (v && v[0] && v[1]) {
                  setRange([v[0], v[1]]);
                }
              }}
            />
            <Button
              icon={<ReloadOutlined />}
              onClick={() => {
                void loadSummary();
                void loadAttributions();
                void loadPostbacks();
                void loadConsents();
              }}
            >
              刷新
            </Button>
          </Space>
        }
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          message="仅服务端确认的留言/订单计入转化；平台回传默认要求同意授予，表单请求内不直连平台 API。平台 token 仅保存于服务端，回显为掩码。"
        />
        <Tabs
          activeKey={activeTab}
          onChange={onTabChange}
          tabBarStyle={{ marginBottom: 24 }}
        >
          <Tabs.TabPane tab="设置" key="setting" forceRender>
            <div style={{ display: activeTab === 'setting' ? 'block' : 'none' }}>
              <Form form={form} layout="vertical" initialValues={{ attribution_model: 'last_click', attribution_window_days: 30, require_ad_consent: true, postback_batch_size: 20, postback_max_attempts: 8, currency: 'USD' }}>
                <Row gutter={16}>
                  <Col span={6}>
                    <Form.Item name="open" label="启用转化归因" valuePropName="checked">
                      <Switch />
                    </Form.Item>
                  </Col>
                  <Col span={6}>
                    <Form.Item name="postback_enabled" label="启用平台回传" valuePropName="checked">
                      <Switch />
                    </Form.Item>
                  </Col>
                  <Col span={6}>
                    <Form.Item name="require_ad_consent" label="回传要求广告同意" valuePropName="checked" extra="需站点开启「需要同意」或「需要 Cookie 同意」并记录到用户显式同意后才放行回传。">
                      <Switch />
                    </Form.Item>
                  </Col>
                  <Col span={6}>
                    <Form.Item name="attribution_model" label="归因模型">
                      <Select
                        options={[
                          { label: '末次点击 (last_click)', value: 'last_click' },
                          { label: '首次点击 (first_click)', value: 'first_click' },
                        ]}
                      />
                    </Form.Item>
                  </Col>
                </Row>
                <Row gutter={16}>
                  <Col span={6}>
                    <Form.Item name="attribution_window_days" label="归因窗口（天，1-90）">
                      <InputNumber min={1} max={90} style={{ width: '100%' }} />
                    </Form.Item>
                  </Col>
                  <Col span={6}>
                    <Form.Item name="postback_batch_size" label="每轮批量（1-100）">
                      <InputNumber min={1} max={100} style={{ width: '100%' }} />
                    </Form.Item>
                  </Col>
                  <Col span={6}>
                    <Form.Item name="postback_max_attempts" label="最大尝试次数（1-20）">
                      <InputNumber min={1} max={20} style={{ width: '100%' }} />
                    </Form.Item>
                  </Col>
                  <Col span={6}>
                    <Form.Item name="currency" label="币种 (ISO 4217)">
                      <Input maxLength={8} />
                    </Form.Item>
                  </Col>
                </Row>
                <Divider orientation="left">广告平台回传</Divider>
                <Row gutter={[16, 16]}>
                  {PLATFORMS.map((p) => (
                    <Col span={12} key={p}>
                      <Card size="small" title={p.toUpperCase()} extra={<Form.Item name={['platforms', p, 'enabled']} valuePropName="checked" noStyle><Switch size="small" /></Form.Item>}>
                        <Form.Item name={['platforms', p, 'account_id']} label="账户 / Pixel ID">
                          <Input placeholder="Pixel ID / UET Tag ID / 转化规则 ID 等" />
                        </Form.Item>
                        <Form.Item name={['platforms', p, 'token']} label="API Token">
                          <Input.Password placeholder="留空或保持 ****** 则沿用已保存密钥" autoComplete="new-password" />
                        </Form.Item>
                        <Form.Item name={['platforms', p, 'endpoint']} label="自定义端点（可选）">
                          <Input placeholder="留空使用平台默认端点" />
                        </Form.Item>
                        <Form.Item name={['platforms', p, 'extra_text']} label="平台附加参数 (JSON)">
                          <Input.TextArea rows={2} placeholder='{"conversion_action":"..."}' />
                        </Form.Item>
                      </Card>
                    </Col>
                  ))}
                </Row>
                <Space style={{ marginTop: 16 }}>
                  <Button type="primary" loading={saving} onClick={() => void handleSaveSetting()}>
                    保存设置
                  </Button>
                </Space>
              </Form>
            </div>
          </Tabs.TabPane>

          <Tabs.TabPane tab="四数对账" key="summary">
            <div style={{ display: activeTab === 'summary' ? 'block' : 'none' }}>
              <Row gutter={[16, 16]}>
                <Col span={6}><Card size="small"><Statistic title="留言线索" value={summary?.leads || 0} /></Card></Col>
                <Col span={6}><Card size="small"><Statistic title="有效线索" value={summary?.qualified_leads || 0} /></Card></Col>
                <Col span={6}><Card size="small"><Statistic title="订单" value={summary?.orders || 0} /></Card></Col>
                <Col span={6}><Card size="small"><Statistic title="带 Click ID 线索率" value={summary?.lead_click_id_rate || 0} suffix="%" precision={2} /></Card></Col>
              </Row>
              <Row gutter={[16, 16]} style={{ marginTop: 16 }}>
                <Col span={6}><Card size="small"><Statistic title="归因结果" value={summary?.attributions || 0} /></Card></Col>
                <Col span={6}><Card size="small"><Statistic title="回传总数" value={summary?.postbacks_total || 0} /></Card></Col>
                <Col span={6}><Card size="small"><Statistic title="回传成功" value={summary?.postbacks_success || 0} /></Card></Col>
                <Col span={6}><Card size="small"><Statistic title="待发 / 死信" value={`${summary?.postbacks_pending || 0} / ${summary?.postbacks_dead || 0}`} /></Card></Col>
              </Row>
              <Table
                size="small"
                style={{ marginTop: 16 }}
                rowKey="platform"
                pagination={false}
                dataSource={summary?.platforms || []}
                columns={[
                  { title: '平台', dataIndex: 'platform', width: 120 },
                  { title: '启用', dataIndex: 'enabled', render: (v: boolean) => (v ? '是' : '否') },
                  { title: '总数', dataIndex: 'total' },
                  { title: '成功', dataIndex: 'success' },
                  { title: '待发', dataIndex: 'pending' },
                  { title: '等待审核', dataIndex: 'hold' },
                  { title: '死信', dataIndex: 'dead' },
                  { title: '跳过', dataIndex: 'skipped' },
                  { title: '取消', dataIndex: 'cancelled' },
                ]}
              />
            </div>
          </Tabs.TabPane>

          <Tabs.TabPane tab="归因结果" key="attribution">
            <div style={{ display: activeTab === 'attribution' ? 'block' : 'none' }}>
              <Space style={{ marginBottom: 12 }} wrap>
                <Select
                  allowClear
                  placeholder="平台"
                  style={{ width: 140 }}
                  value={attrFilters.platform}
                  onChange={(v) => setAttrFilters((prev) => ({ ...prev, platform: v }))}
                  options={PLATFORMS.map((p) => ({ label: p, value: p }))}
                />
                <Select
                  allowClear
                  placeholder="转化事件"
                  style={{ width: 180 }}
                  value={attrFilters.conversion_name}
                  onChange={(v) => setAttrFilters((prev) => ({ ...prev, conversion_name: v }))}
                  options={['generate_lead', 'qualify_lead', 'disqualify_lead', 'order_submit'].map((v) => ({ label: v, value: v }))}
                />
                <Select
                  allowClear
                  placeholder="状态"
                  style={{ width: 140 }}
                  value={attrFilters.status}
                  onChange={(v) => setAttrFilters((prev) => ({ ...prev, status: v }))}
                  options={['pending', 'sent', 'failed', 'skipped', 'cancelled', 'disqualified'].map((v) => ({ label: v, value: v }))}
                />
                <Input.Search
                  allowClear
                  placeholder="Click ID / Event ID / 落地页"
                  style={{ width: 260 }}
                  onSearch={(v) => setAttrFilters((prev) => ({ ...prev, keyword: v }))}
                />
                <Button onClick={() => void loadAttributions()}>查询</Button>
              </Space>
              <Table
                size="small"
                rowKey="id"
                loading={attrLoading}
                dataSource={attributions}
                columns={attrColumns}
                pagination={{
                  total: attrTotal,
                  pageSize: 20,
                  onChange: (page) => setAttrFilters((prev) => ({ ...prev, current: page })),
                }}
              />
            </div>
          </Tabs.TabPane>

          <Tabs.TabPane tab="回传账本" key="postback">
            <div style={{ display: activeTab === 'postback' ? 'block' : 'none' }}>
              <Space style={{ marginBottom: 12 }} wrap>
                <Select
                  allowClear
                  placeholder="平台"
                  style={{ width: 140 }}
                  value={postbackFilters.platform}
                  onChange={(v) => setPostbackFilters((prev) => ({ ...prev, platform: v }))}
                  options={PLATFORMS.map((p) => ({ label: p, value: p }))}
                />
                <Select
                  allowClear
                  placeholder="状态"
                  style={{ width: 140 }}
                  value={postbackFilters.status}
                  onChange={(v) => setPostbackFilters((prev) => ({ ...prev, status: v }))}
                  options={['pending', 'hold', 'sending', 'success', 'dead', 'skipped', 'cancelled'].map((v) => ({ label: v, value: v }))}
                />
                <Button onClick={() => void loadPostbacks()}>查询</Button>
              </Space>
              <Table
                size="small"
                rowKey="id"
                loading={postbackLoading}
                dataSource={postbacks}
                columns={postbackColumns}
                pagination={{
                  total: postbackTotal,
                  pageSize: 20,
                  onChange: (page) => setPostbackFilters((prev) => ({ ...prev, current: page })),
                }}
              />
            </div>
          </Tabs.TabPane>

          <Tabs.TabPane tab="同意记录" key="consent">
            <div style={{ display: activeTab === 'consent' ? 'block' : 'none' }}>
              <Space style={{ marginBottom: 12 }}>
                <Select
                  allowClear
                  placeholder="同意状态"
                  style={{ width: 150 }}
                  value={consentState || undefined}
                  onChange={(v) => setConsentState(v || '')}
                  options={[
                    { label: 'granted', value: 'granted' },
                    { label: 'denied', value: 'denied' },
                  ]}
                />
                <Button onClick={() => void loadConsents()}>查询</Button>
              </Space>
              <Table
                size="small"
                rowKey="id"
                loading={consentLoading}
                dataSource={consents}
                columns={consentColumns}
                pagination={{
                  total: consentTotal,
                  pageSize: 20,
                  onChange: (page) => void getConversionConsent({ state: consentState, current: page }).then((res) => {
                    if (res?.code === 0) {
                      setConsents(Array.isArray(res.data) ? res.data : []);
                      setConsentTotal(Number(res.total || 0));
                    }
                  }),
                }}
              />
            </div>
          </Tabs.TabPane>
        </Tabs>
      </Card>

      <Modal
        title="人工判定线索"
        open={!!markTarget}
        onCancel={() => setMarkTarget(null)}
        onOk={() => void handleMarkSubmit()}
      >
        <Form form={markForm} layout="vertical">
          <Form.Item name="stage" label="判定结果" rules={[{ required: true }]}>
            <Select
              options={[
                { label: '有效线索 (qualify_lead)', value: 'qualified' },
                { label: '无效线索 (disqualify_lead)', value: 'disqualified' },
              ]}
            />
          </Form.Item>
          <Form.Item name="reason" label="无效原因（判无效时填写）">
            <Input.TextArea rows={3} maxLength={200} />
          </Form.Item>
        </Form>
      </Modal>
    </NewContainer>
  );
};

const StatisticAttribution: React.FC = () => (
  <VipGate
    tip={<FormattedMessage id="statistic.runtime.attribution.vip-tip" />}
  >
    <StatisticAttributionContent />
  </VipGate>
);

export default StatisticAttribution;
