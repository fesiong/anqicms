import {
  pluginGeoAudit,
  pluginGeoAuditLatest,
  pluginGeoAuditStatus,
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
import { FormattedMessage, useIntl } from '@umijs/max';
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
  Row,
  Space,
  Table,
  Tabs,
  Tag,
} from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';

let pollingTimer: any = null;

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

const statusText = (status: string) => {
  switch (status) {
    case 'pass':
      return '通过';
    case 'partial':
      return '部分通过';
    case 'fail':
      return '不通过';
    default:
      return '待确认';
  }
};

const PluginGeo: React.FC<any> = () => {
  const settingFormRef = useRef<ProFormInstance>();
  const manualFormRef = useRef<ProFormInstance>();
  const [setting, setSetting] = useState<any>({});
  const [fetched, setFetched] = useState<boolean>(false);
  const [auditStatus, setAuditStatus] = useState<any>(null);
  const [report, setReport] = useState<any>(null);
  const [auditing, setAuditing] = useState<boolean>(false);
  const intl = useIntl();

  const getSetting = async () => {
    const res = await pluginGetGeoSetting();
    setSetting(res.data || {});
    setFetched(true);
  };

  const getLatest = async () => {
    const res = await pluginGeoAuditLatest();
    setReport(res.data || null);
  };

  useEffect(() => {
    getSetting();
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
        message.success('审计完成');
        getLatest();
      } else {
        message.error(data.msg || '审计失败');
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

  const manualChecks = [
    { id: 'G-12', title: '答案块是否结论性' },
    { id: 'G-19', title: '引用来源是否原始发布方' },
    { id: 'G-22', title: '具名引述是否真实' },
    { id: 'G-24', title: '五处载体是否一致' },
  ];

  const resultColumns = [
    { title: '编号', dataIndex: 'id', width: 70 },
    { title: '检查项', dataIndex: 'title' },
    {
      title: '结论',
      dataIndex: 'status',
      width: 100,
      render: (v: string) => <Tag color={statusColor(v)}>{statusText(v)}</Tag>,
    },
    {
      title: '得分',
      width: 90,
      render: (_: any, row: any) => `${row.score} / ${row.weight}`,
    },
    {
      title: '证据',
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
      title: '修复建议',
      dataIndex: 'suggestion',
      width: 260,
      render: (v: string) => <span style={{ fontSize: 12 }}>{v}</span>,
    },
  ];

  return (
    <Card>
      <Tabs
        items={[
          {
            key: 'setting',
            label: '实体配置',
            children: fetched ? (
              <>
                <Alert
                  type="info"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message="这里是全站实体的唯一事实源"
                  description="JSON-LD、页脚、联系页、llms.txt 与 GEO 审计都读这一份；旧的结构化数据/联系设置/系统设置只作为首次迁移的种子。"
                />
                <ProForm
                  formRef={settingFormRef}
                  initialValues={setting}
                  onFinish={onSaveSetting}
                  submitter={{
                    searchConfig: { submitText: '保存配置' },
                  }}
                >
                  <ProFormRadio.Group
                    name="open"
                    label="启用实体配置"
                    options={[
                      { label: '启用', value: true },
                      { label: '关闭', value: false },
                    ]}
                  />
                  <Divider orientation="left">实体标识</Divider>
                  <Row gutter={16}>
                    <Col span={8}>
                      <ProFormSelect
                        name="entity_type"
                        label="实体类型"
                        options={[
                          { label: '组织', value: 'Organization' },
                          { label: '个人', value: 'Person' },
                        ]}
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText name="name" label="企业名称" />
                    </Col>
                    <Col span={8}>
                      <ProFormText name="legal_name" label="工商全称" />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="unified_social_credit_code"
                        label="统一社会信用代码"
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText
                        name="founding_date"
                        label="成立日期"
                        placeholder="2020-01-01"
                      />
                    </Col>
                    <Col span={8}>
                      <ProFormText name="url" label="官网地址" />
                    </Col>
                    <Col span={8}>
                      <ProFormText name="logo" label="Logo 地址" />
                    </Col>
                    <Col span={16}>
                      <ProFormSelect
                        name="area_served"
                        label="服务区域"
                        fieldProps={{ mode: 'tags' }}
                        placeholder="输入后回车，如 杭州、长三角"
                      />
                    </Col>
                    <Col span={24}>
                      <ProFormTextArea
                        name="description"
                        label="实体描述"
                        maxLength={300}
                      />
                    </Col>
                  </Row>

                  <Divider orientation="left">联系方式</Divider>
                  <Row gutter={16}>
                    <Col span={8}>
                      <ProFormText name="telephone" label="电话" />
                    </Col>
                    <Col span={8}>
                      <ProFormText name="email" label="邮箱" />
                    </Col>
                    <Col span={8}>
                      <ProFormText name="postal_code" label="邮编" />
                    </Col>
                    <Col span={12}>
                      <ProFormText name="street_address" label="街道地址" />
                    </Col>
                    <Col span={4}>
                      <ProFormText name="address_locality" label="城市" />
                    </Col>
                    <Col span={4}>
                      <ProFormText name="address_region" label="省/州" />
                    </Col>
                    <Col span={4}>
                      <ProFormText name="address_country" label="国家代码" />
                    </Col>
                    <Col span={6}>
                      <ProFormText name="geo_latitude" label="纬度" />
                    </Col>
                    <Col span={6}>
                      <ProFormText name="geo_longitude" label="经度" />
                    </Col>
                  </Row>

                  <Divider orientation="left">资质（hasCredential）</Divider>
                  <ProFormList
                    name="credentials"
                    creatorButtonProps={{ creatorButtonText: '添加资质' }}
                  >
                    <Row gutter={12}>
                      <Col span={8}>
                        <ProFormText name="name" label="资质名称" />
                      </Col>
                      <Col span={6}>
                        <ProFormText name="issuer" label="颁发机构" />
                      </Col>
                      <Col span={5}>
                        <ProFormText name="number" label="证书编号" />
                      </Col>
                      <Col span={5}>
                        <ProFormText name="date" label="取得/有效期" />
                      </Col>
                    </Row>
                  </ProFormList>

                  <Divider orientation="left">第三方档案（sameAs，带类型）</Divider>
                  <ProFormList
                    name="same_as"
                    creatorButtonProps={{ creatorButtonText: '添加档案' }}
                  >
                    <Row gutter={12}>
                      <Col span={6}>
                        <ProFormSelect
                          name="type"
                          label="类型"
                          options={[
                            { label: '百科', value: 'baike' },
                            { label: '地图', value: 'map' },
                            { label: '工商', value: 'business' },
                            { label: '公众号', value: 'wechat' },
                            { label: '代码托管', value: 'github' },
                            { label: '其它', value: 'other' },
                          ]}
                        />
                      </Col>
                      <Col span={18}>
                        <ProFormText name="url" label="URL" />
                      </Col>
                    </Row>
                  </ProFormList>

                  <Divider orientation="left">表述约束</Divider>
                  <Row gutter={16}>
                    <Col span={12}>
                      <ProFormSelect
                        name="required_phrases"
                        label="必用表述"
                        fieldProps={{ mode: 'tags' }}
                        extra="例如工商全称、备案号；审计会逐页检查是否出现"
                      />
                    </Col>
                    <Col span={12}>
                      <ProFormSelect
                        name="forbidden_phrases"
                        label="禁用表述"
                        fieldProps={{ mode: 'tags' }}
                        extra="例如「最」「第一」「国家级」等绝对化用语"
                      />
                    </Col>
                  </Row>
                </ProForm>
              </>
            ) : null,
          },
          {
            key: 'manual',
            label: '人工判读',
            children: (
              <>
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message="这四项机器判不了，未确认一律记为 unknown"
                  description="机器只提供候选与证据；不确认不会默认通过，也不会因为没填而报错。"
                />
                <ProForm
                  formRef={manualFormRef}
                  initialValues={setting}
                  onFinish={onSaveManual}
                  submitter={{
                    searchConfig: { submitText: '保存判读结论' },
                  }}
                >
                  {manualChecks.map((check) => (
                    <Card
                      key={check.id}
                      size="small"
                      style={{ marginBottom: 12 }}
                      title={`${check.id} ${check.title}`}
                    >
                      <ProFormRadio.Group
                        name={['manual', check.id, 'verdict']}
                        label="结论"
                        options={[
                          { label: '通过', value: 'pass' },
                          { label: '不通过', value: 'fail' },
                        ]}
                      />
                      <ProFormTextArea
                        name={['manual', check.id, 'note']}
                        label="说明"
                        maxLength={300}
                      />
                    </Card>
                  ))}
                </ProForm>
              </>
            ),
          },
          {
            key: 'audit',
            label: '就绪度审计',
            children: (
              <>
                <Space style={{ marginBottom: 16 }}>
                  <Button type="primary" loading={auditing} onClick={startAudit}>
                    开始审计
                  </Button>
                  <span style={{ color: '#888' }}>
                    会用站点自己的地址真实抓取，超时 2 秒、并发 2，通常 30-60 秒完成
                  </span>
                </Space>

                {auditing && auditStatus ? (
                  <div style={{ marginBottom: 16 }}>
                    <Progress percent={auditStatus.percent || 0} />
                    <span style={{ color: '#888' }}>
                      {auditStatus.stage || '准备中'}
                      {auditStatus.total > 0
                        ? `（${auditStatus.current}/${auditStatus.total}）`
                        : ''}
                    </span>
                  </div>
                ) : null}

                {report ? (
                  <>
                    <Descriptions bordered size="small" column={4}>
                      <Descriptions.Item label="总分">
                        <span style={{ fontSize: 20 }}>{report.score}</span>
                      </Descriptions.Item>
                      <Descriptions.Item label="等级">
                        <Tag color={gradeColor(report.grade)}>
                          {report.grade}
                        </Tag>
                      </Descriptions.Item>
                      <Descriptions.Item label="否决项失败">
                        {report.veto_failed}
                      </Descriptions.Item>
                      <Descriptions.Item label="耗时">
                        {Math.round((report.duration_ms || 0) / 100) / 10}s
                      </Descriptions.Item>
                      <Descriptions.Item label="检查口径">
                        {report.check_version}
                      </Descriptions.Item>
                      <Descriptions.Item label="审计地址" span={2}>
                        {report.base_url}
                      </Descriptions.Item>
                      <Descriptions.Item label="时间">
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
                        message="本次审计失败"
                        description={report.fail_reason}
                      />
                    ) : null}

                    <Divider orientation="left">维度分</Divider>
                    <Row gutter={16}>
                      {(report.dimensions || []).map((dim: any) => (
                        <Col span={8} key={dim.key} style={{ marginBottom: 12 }}>
                          <Card size="small">
                            <Space>
                              <Badge
                                status={dim.score >= 80 ? 'success' : dim.score >= 60 ? 'warning' : 'error'}
                              />
                              <b>{dim.name}</b>
                              <span>{dim.score}</span>
                            </Space>
                            <Progress
                              percent={dim.score}
                              size="small"
                              showInfo={false}
                            />
                            <div style={{ fontSize: 12, color: '#888' }}>
                              通过 {dim.pass} / 部分 {dim.partial} / 不通过{' '}
                              {dim.fail} / 待确认 {dim.unknown}
                            </div>
                          </Card>
                        </Col>
                      ))}
                    </Row>

                    <Divider orientation="left">逐条结果</Divider>
                    <Table
                      rowKey="id"
                      size="small"
                      pagination={false}
                      dataSource={report.results || []}
                      columns={resultColumns as any}
                    />

                    <Divider orientation="left">采样清单</Divider>
                    <Table
                      rowKey="url"
                      size="small"
                      pagination={{ pageSize: 10 }}
                      dataSource={report.samples?.list || []}
                      columns={[
                        { title: 'URL', dataIndex: 'url' },
                        { title: '类型', dataIndex: 'kind', width: 100 },
                        { title: '状态码', dataIndex: 'status', width: 90 },
                      ]}
                    />
                    {(report.samples?.warnings || []).length > 0 ? (
                      <Alert
                        style={{ marginTop: 12 }}
                        type="warning"
                        message="采样告警"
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
                    message={<FormattedMessage id="plugin.geo.audit.empty" defaultMessage="还没有审计报告" />}
                  />
                )}
              </>
            ),
          },
        ]}
      />
    </Card>
  );
};

export default PluginGeo;
