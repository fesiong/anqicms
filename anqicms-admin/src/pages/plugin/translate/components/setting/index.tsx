import { useVipModal } from '@/components/vipModal';
import {
  pluginGetTranslateConfig,
  pluginSaveTranslateConfig,
  pluginTestTranslateConfig,
  pluginTranslateLogs,
} from '@/services';
import {
  ActionType,
  ProColumns,
  ProForm,
  ProFormInstance,
  ProFormRadio,
  ProFormText,
  ProTable,
} from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { Alert, Button, Card, Col, Modal, Row, message } from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';

export type TranslateSettingProps = {
  /**
   * 嵌入「AI统一配置」时隐藏「前往 AI 配置」的跳转提示——
   * 此时用户已经在 AI 配置页里，再跳一次只会切回默认 tab。
   */
  embedded?: boolean;
};

/**
 * 翻译配置表单 + 翻译日志。
 * 从独立页面抽离，供 /plugin/system/translate 兼容路由与
 * 「设置 → AI统一配置 → 翻译配置」tab 共用。
 */
const TranslateSetting: React.FC<TranslateSettingProps> = ({ embedded }) => {
  const { isVip, checkVip, VipModal } = useVipModal();
  const actionRef = useRef<ActionType>();
  const formRef = useRef<ProFormInstance<any>>();
  const [testing, setTesting] = useState<boolean>(false);
  const [setting, setSetting] = useState<any>({});
  const [fetched, setFetched] = useState<boolean>(false);
  const [engine, setEngine] = useState<string>('');
  const [logVisible, setLogVisible] = useState<boolean>(false);
  const intl = useIntl();

  const getSetting = async () => {
    const res = await pluginGetTranslateConfig();
    const nextSetting = res.data || {};
    setSetting(nextSetting);
    setEngine(nextSetting.engine || '');
    setFetched(true);
  };

  useEffect(() => {
    getSetting();
  }, []);

  const onSubmit = async (data: any) => {
    const values = Object.assign(setting, data);
    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    pluginSaveTranslateConfig(values)
      .then((res) => {
        message.success(res.msg);
      })
      .catch((err) => {
        console.log(err);
      })
      .finally(() => {
        hide();
      });
  };

  const handleChangeEngine = (e: any) => {
    setEngine(e.target.value);
  };

  const handleShowPushLog = () => {
    setLogVisible(true);
  };

  // 测试的是表单当前值（可能还没保存），不读翻译缓存、不写翻译日志。
  const handleTestConfig = async () => {
    const values = formRef.current?.getFieldsValue(true) || {};
    setTesting(true);
    const hide = message.loading(
      intl.formatMessage({ id: 'plugin.config-test.testing' }),
      0,
    );
    try {
      const res = await pluginTestTranslateConfig(values);
      if (res.code === 0) {
        Modal.success({
          title: intl.formatMessage(
            { id: 'plugin.config-test.success' },
            { result: res.data?.result || '' },
          ),
        });
      } else {
        message.error(res.msg || '测试失败');
      }
    } catch (err) {
      console.log(err);
      message.error('测试失败');
    } finally {
      hide();
      setTesting(false);
    }
  };

  const columns: ProColumns<any>[] = [
    {
      title: 'ID',
      dataIndex: 'id',
      hideInSearch: true,
    },
    {
      title: intl.formatMessage({ id: 'plugin.aigenerate.time' }),
      width: 160,
      dataIndex: 'created_time',
      render: (text, record) =>
        dayjs(record.created_time * 1000).format('YYYY-MM-DD HH:mm'),
    },
    {
      title: intl.formatMessage({ id: 'plugin.translate.lang' }),
      width: 160,
      dataIndex: 'from',
      render: (_, record) => (
        <span>
          {record.from} -&gt; {record.to}
        </span>
      ),
    },
    {
      title: intl.formatMessage({ id: 'content.translate.origin-content' }),
      width: 160,
      dataIndex: 'origin_title',
    },
    {
      title: intl.formatMessage({ id: 'plugin.translate.result' }),
      dataIndex: 'title',
    },
  ];

  return (
    <>
      <Card>
        <Alert
          message={
            <div>
              <span>
                <FormattedMessage id="plugin.translate.tips" />
              </span>
              <Button size="small" onClick={handleShowPushLog}>
                <FormattedMessage id="plugin.translate.view-log" />
              </Button>
            </div>
          }
        />
        <div className="mt-normal">
          {fetched && (
            <ProForm formRef={formRef} onFinish={onSubmit} initialValues={setting}>
              <ProFormRadio.Group
                name="engine"
                label={intl.formatMessage({
                  id: 'plugin.translate.engine',
                })}
                fieldProps={{
                  onChange: handleChangeEngine,
                }}
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'plugin.translate.engine.anqicms',
                    }),
                    value: '',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'plugin.translate.engine.ai',
                    }),
                    value: 'ai',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'plugin.translate.engine.baidu',
                    }),
                    value: 'baidu',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'plugin.translate.engine.youdao',
                    }),
                    value: 'youdao',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'plugin.translate.engine.deepl',
                    }),
                    value: 'deepl',
                  },
                ]}
                disabled={isVip === false}
                extra={
                  !isVip ? (
                    <div
                      className="link"
                      onClick={() => {
                        checkVip(() => {});
                      }}
                    >
                      <FormattedMessage id="plugin.translate.vip-tip" />
                    </div>
                  ) : null
                }
              />
              {engine === 'ai' && !embedded && (
                <div>
                  <div
                    className="link mb-normal"
                    onClick={() => {
                      history.push('/setting/ai');
                    }}
                  >
                    <FormattedMessage id="plugin.translate.ai-config-tips" />
                  </div>
                </div>
              )}
              {engine === 'baidu' && (
                <Card
                  size="small"
                  title={intl.formatMessage({
                    id: 'plugin.translate.engine.baidu',
                  })}
                  bordered={false}
                >
                  <ProFormText
                    name="baidu_app_id"
                    label={intl.formatMessage({
                      id: 'plugin.translate.engine.baidu.app-id',
                    })}
                  />
                  <ProFormText
                    name="baidu_app_secret"
                    label={intl.formatMessage({
                      id: 'plugin.translate.engine.baidu.app-secret',
                    })}
                  />
                </Card>
              )}
              {engine === 'youdao' && (
                <Card
                  size="small"
                  title={intl.formatMessage({
                    id: 'plugin.translate.engine.youdao',
                  })}
                  bordered={false}
                >
                  <ProFormText
                    name="youdao_app_key"
                    label={intl.formatMessage({
                      id: 'plugin.translate.engine.youdao.app-id',
                    })}
                  />
                  <ProFormText
                    name="youdao_app_secret"
                    label={intl.formatMessage({
                      id: 'plugin.translate.engine.youdao.app-secret',
                    })}
                  />
                </Card>
              )}
              {engine === 'deepl' && (
                <Card
                  size="small"
                  title={intl.formatMessage({
                    id: 'plugin.translate.engine.deepl',
                  })}
                  bordered={false}
                >
                  <ProFormText
                    name="deepl_auth_key"
                    label={intl.formatMessage({
                      id: 'plugin.translate.engine.deepl.auth-key',
                    })}
                  />
                </Card>
              )}
              <div className="mt-normal mb-normal">
                <Button
                  onClick={handleTestConfig}
                  loading={testing}
                  disabled={!engine || isVip === false}
                >
                  {intl.formatMessage({ id: 'plugin.config-test.button' })}
                </Button>
              </div>
            </ProForm>
          )}
        </div>
      </Card>
      <Modal
        title={intl.formatMessage({ id: 'plugin.translate.logs' })}
        width={900}
        open={logVisible}
        onCancel={() => {
          setLogVisible(false);
        }}
        onOk={() => {
          setLogVisible(false);
        }}
      >
        <ProTable<any>
          actionRef={actionRef}
          rowKey="name"
          search={false}
          tableAlertOptionRender={false}
          request={async (params) => {
            return pluginTranslateLogs(params);
          }}
          columnsState={{
            persistenceKey: 'translate-log-table',
            persistenceType: 'localStorage',
          }}
          columns={columns}
          pagination={false}
          expandable={{
            expandedRowRender: (record) => (
              <Row gutter={16}>
                <Col span={12}>
                  <div className="mt-normal">
                    <div className="font-bold">
                      {intl.formatMessage({
                        id: 'content.translate.origin-content',
                      })}
                    </div>
                    <div className="mt-normal">{record.origin_content}</div>
                  </div>
                </Col>
                <Col span={12}>
                  <div className="mt-normal">
                    <div className="font-bold">
                      {intl.formatMessage({ id: 'plugin.translate.result' })}
                    </div>
                    <div className="mt-normal">{record.content}</div>
                  </div>
                </Col>
              </Row>
            ),
            rowExpandable: (record) => record.origin_content !== '',
          }}
        />
      </Modal>
      <VipModal />
    </>
  );
};

export default TranslateSetting;
