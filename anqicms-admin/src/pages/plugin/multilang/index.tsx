import AttachmentSelect from '@/components/attachment';
import { useVipModal } from '@/components/vipModal';
import WebsiteForm from '@/pages/website/components/form';
import {
  getSubsiteAdminLoginUrl,
  pluginGetMultiLangCachePrewarmStatus,
  pluginGetMultiLangConfig,
  pluginGetMultiLangSites,
  pluginGetMultiLangSyncStatus,
  pluginGetMultiLangValidSites,
  pluginPrewarmMultiLangTranslateCache,
  pluginRemoveMultiLangSite,
  pluginSaveMultiLangConfig,
  pluginSaveMultiLangSite,
  pluginSyncMultiLangSiteContent,
} from '@/services';
import { getLanguageIcon, supportLanguages } from '@/utils';
import { getTimezoneOptions } from '@/pages/setting/timezoneOptions';
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import {
  ActionType,
  ModalForm,
  PageContainer,
  ProColumns,
  ProForm,
  ProFormInstance,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProTable,
} from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import {
  Alert,
  Avatar,
  Button,
  Card,
  Checkbox,
  Image,
  Modal,
  Progress,
  Space,
  Tag,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';
import TranslateHtmlCache from './components/htmlCache';
import TranslateHtmlLog from './components/htmlLog';
import TranslateTextLog from './components/textLog';

let running = false;
let intXhr: any = null;

const PluginMultiLang: React.FC<any> = () => {
  const { isVip, checkVip, VipModal } = useVipModal();
  const formRef = React.createRef<ProFormInstance>();
  const actionRef = useRef<ActionType>();
  const [limiterSetting, setLimiterSetting] = useState<any>({});
  const [fetched, setFetched] = useState<boolean>(false);
  const [currentSite, setCurrentSite] = useState<any>({});
  const [editVisible, setEditVisible] = useState<boolean>(false);
  const [historyVisible, setHistoryVisible] = useState<boolean>(false);
  const [textLogVisible, setTextLogVisible] = useState<boolean>(false);
  const [cacheVisible, setCacheVisible] = useState<boolean>(false);
  const [addNewSiteVisible, setAddNewSiteVisible] = useState<boolean>(false);
  const [multiSites, setMultiSites] = useState<any[]>([]);
  const [defaultSite, setDefaultSite] = useState<any>({});
  const [langOptions, setLangOptions] = useState<any[]>([]);
  const [siteType, setSiteType] = useState<any>('multi');
  const [showType, setShowType] = useState<string>('');
  const [syncSite, setSyncSite] = useState<any>(null);
  const [syncConfirmVisible, setSyncConfirmVisible] = useState<boolean>(false);
  const [task, setTask] = useState<any>(null);
  const [prewarmSite, setPrewarmSite] = useState<any>(null);
  const [prewarmConfirmVisible, setPrewarmConfirmVisible] =
    useState<boolean>(false);
  const [prewarmVisible, setPrewarmVisible] = useState<boolean>(false);
  const [prewarmTask, setPrewarmTask] = useState<any>(null);
  const [prewarmForce, setPrewarmForce] = useState<boolean>(false);
  const prewarmTimer = useRef<any>(null);
  const [activeTabKey, setActiveTabKey] = useState<string>('setting');
  // 已访问过的 tab 常驻挂载（仅切换显示），避免切换 tab 时表单被卸载丢失未保存输入
  const [visitedTabs, setVisitedTabs] = useState<string[]>(['setting']);

  const intl = useIntl();

  // 统一的接口错误展示：umi 的 request 只在登录失效时 reject，
  // 业务失败（code != 0）仍会走 then，因此两个分支都必须显式处理。
  const showRequestError = (err: any) => {
    message.error(err?.msg || err?.message || String(err));
  };
  const ensureSuccess = (res: any) => {
    if (res?.code !== 0) {
      message.error(res?.msg || String(res?.code ?? ''));
      return false;
    }
    return true;
  };

  const stopPrewarmPolling = () => {
    if (prewarmTimer.current) {
      clearInterval(prewarmTimer.current);
      prewarmTimer.current = null;
    }
  };

  const pollPrewarmStatus = () => {
    pluginGetMultiLangCachePrewarmStatus()
      .then((res: any) => {
        if (!res.data) {
          stopPrewarmPolling();
          return;
        }
        setPrewarmTask(res.data);
        if (res.data.finished) {
          stopPrewarmPolling();
        }
      })
      .catch(() => {
        stopPrewarmPolling();
      });
  };

  useEffect(() => () => stopPrewarmPolling(), []);

  const handlePrewarm = (record: any) => {
    setPrewarmSite(record);
    setPrewarmForce(false);
    setPrewarmConfirmVisible(true);
  };

  const startPrewarm = () => {
    if (!prewarmSite) {
      return;
    }
    pluginPrewarmMultiLangTranslateCache({
      language: prewarmSite.language,
      force: prewarmForce,
    })
      .then((res: any) => {
        if (res.code !== 0) {
          message.error(res.msg);
          return;
        }
        setPrewarmConfirmVisible(false);
        setPrewarmVisible(true);
        setPrewarmTask(null);
        stopPrewarmPolling();
        pollPrewarmStatus();
        prewarmTimer.current = setInterval(pollPrewarmStatus, 1000);
      })
      .catch((err: any) => {
        showRequestError(err);
      });
  };

  const syncTask = async () => {
    pluginGetMultiLangSyncStatus()
      .then((res) => {
        // 这是每秒一次的轮询，失败时静默等待下一轮，避免刷屏。
        if (res.code !== 0) {
          return;
        }
        if (res.data) {
          running = true;
          setTask(res.data);
        } else {
          if (running) {
            running = false;
            actionRef.current?.reload();
          }
          clearInterval(intXhr);
          setTask(null);
        }
      })
      .catch(() => {
        // 轮询失败不打断页面使用：下一轮会重新拉取。
      });
  };

  const getSetting = async () => {
    try {
      const res = await pluginGetMultiLangConfig();
      if (!ensureSuccess(res)) {
        return;
      }
      let setting = res.data || {};
      // 需要转换数组成字符串
      setting.site_type = setting.site_type || 'multi';
      setSiteType(setting.site_type);
      setShowType(setting.type);
      setLimiterSetting(setting);
      setFetched(true);
    } catch (err) {
      showRequestError(err);
    }
  };

  useEffect(() => {
    getSetting();
    setLangOptions(
      supportLanguages.map((item) => {
        return {
          label: item.label,
          value: item.value,
        };
      }),
    );
    // 进入页面的时候查询一次task
    syncTask();
    // 如果之前有未完成的翻译预缓存任务，恢复进度弹窗
    pluginGetMultiLangCachePrewarmStatus()
      .then((res: any) => {
        if (res.data && !res.data.finished) {
          setPrewarmTask(res.data);
          setPrewarmVisible(true);
          prewarmTimer.current = setInterval(pollPrewarmStatus, 1000);
        }
      })
      .catch(() => {
        // 状态查询失败不影响页面其它功能。
      });
    // 定时查询task
    intXhr = setInterval(() => {
      syncTask();
    }, 1000);
    return () => {
      running = false;
      clearInterval(intXhr);
    };
  }, []);

  const onSubmit = async (values: any) => {
    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    let setting = values;

    pluginSaveMultiLangConfig(setting)
      .then((res) => {
        if (!ensureSuccess(res)) {
          return;
        }
        message.success(res.msg);
        getSetting();
        actionRef.current?.reloadAndRest?.();
      })
      .catch((err) => {
        showRequestError(err);
      })
      .finally(() => {
        hide();
      });
  };

  const handleRemoveItem = (record: any) => {
    // remove site
    Modal.confirm({
      title: intl.formatMessage({
        id: 'plugin.multilang.remove.confirm',
      }),
      onOk: () => {
        pluginRemoveMultiLangSite(record)
          .then((res) => {
            if (!ensureSuccess(res)) {
              return;
            }
            message.success(res.msg);
            actionRef.current?.reloadAndRest?.();
          })
          .catch((err) => {
            showRequestError(err);
          });
      },
    });
  };

  const onSubmitSite = async (values: any) => {
    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );

    const postData = Object.assign(currentSite, values);
    pluginSaveMultiLangSite(postData)
      .then((res) => {
        if (!ensureSuccess(res)) {
          return;
        }
        message.success(res.msg);
        setEditVisible(false);
        actionRef.current?.reloadAndRest?.();
      })
      .catch((err) => {
        showRequestError(err);
      })
      .finally(() => {
        hide();
      });
  };

  const handleSyncData = (record: any) => {
    setSyncSite(record);
    setSyncConfirmVisible(true);
  };

  const syncSiteData = (focus: boolean) => {
    // sync website data
    syncSite.focus = focus;
    pluginSyncMultiLangSiteContent(syncSite)
      .then((res) => {
        if (!ensureSuccess(res)) {
          return;
        }
        message.success(res.msg);
        actionRef.current?.reloadAndRest?.();
        // 马上执行一遍
        intXhr = setInterval(() => {
          syncTask();
        }, 1000);
      })
      .catch((err) => {
        showRequestError(err);
      })
      .finally(() => {
        setSyncConfirmVisible(false);
      });
  };

  const handleSearchLang = (val: string) => {
    // 如果没有匹配到，则才添加
    if (langOptions.length > supportLanguages.length) {
      langOptions.splice(langOptions.length - 1, 1);
    }
    if (
      !langOptions.find(
        (item) =>
          item.value.indexOf(val) !== -1 || item.label.indexOf(val) !== -1,
      )
    ) {
      langOptions.push({
        label: val,
        value: val,
      });
      setLangOptions([...langOptions]);
    }
  };

  const handleChangeLanguage = (val: string) => {
    currentSite.language = val;
    setCurrentSite({ ...currentSite });
  };

  const handleLoginAdmin = (record: any) => {
    getSubsiteAdminLoginUrl({ site_id: record.id }).then((res) => {
      if (res.code !== 0) {
        message.error(res.msg);
      } else {
        window.open(res.data);
      }
    });
  };

  const handleCleanLogo = () => {
    currentSite.language_icon = '';
    setCurrentSite({ ...currentSite });
  };

  const handleSelectImage = (row: any) => {
    currentSite.language_icon = row.file_path;
    setCurrentSite({ ...currentSite });
  };

  const handleSelectSite = (val: any) => {
    if (val === 0) {
      setEditVisible(false);
      setAddNewSiteVisible(true);
    }
  };

  const onSubmitNewSite = async () => {
    setAddNewSiteVisible(false);
    setEditVisible(true);
  };

  const handleAddSite = () => {
    // 新增语言站点默认沿用主站点时区，避免空白回显。
    const newSite = { timezone: defaultSite?.timezone || '' };
    if (multiSites.length > 1) {
      checkVip(() => {
        setCurrentSite(newSite);
        setEditVisible(true);
      }, intl.formatMessage({ id: 'plugin.multilang.vip-tip' }));
    } else {
      setCurrentSite(newSite);
      setEditVisible(true);
    }
  };

  const columns: ProColumns<any>[] = [
    {
      title: 'ID',
      dataIndex: 'id',
    },
    {
      title: intl.formatMessage({ id: 'plugin.multilang.name' }),
      dataIndex: 'name',
    },
    {
      title: intl.formatMessage({ id: 'plugin.multilang.domain' }),
      dataIndex: 'base_url',
    },
    {
      title: intl.formatMessage({ id: 'plugin.multilang.language' }),
      dataIndex: 'language',
      render: (text: any) => (
        <div>
          {supportLanguages.find((item) => item.value === text)?.label || text}
        </div>
      ),
    },
    {
      title: intl.formatMessage({ id: 'plugin.multilang.timezone' }),
      dataIndex: 'timezone',
      hidden: siteType !== 'single',
      render: (text: any) => <span>{text || '-'}</span>,
    },
    {
      title: intl.formatMessage({ id: 'plugin.multilang.icon' }),
      dataIndex: 'language_icon',
      render: (_, record) => (
        <div style={{ fontSize: 24 }}>
          {record.language_icon ? (
            <img src={record.language_icon} style={{ width: 30, height: 30 }} />
          ) : (
            getLanguageIcon(record.language)
          )}
        </div>
      ),
    },
    {
      title: intl.formatMessage({ id: 'plugin.multilang.sync-time' }),
      dataIndex: 'sync_time',
      hidden: siteType === 'single',
      render: (_, record) => {
        return (
          <div>
            <div>
              {record.sync_time > 0
                ? dayjs(record.sync_time * 1000).format('YYYY-MM-DD HH:mm')
                : '-'}
            </div>
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      render: (text: any, record) => (
        <Space size={20}>
          <a
            onClick={() => {
              setCurrentSite(record);
              setEditVisible(true);
            }}
          >
            <FormattedMessage id="setting.action.edit" />
          </a>
          {!record.is_main ? (
            <>
              {siteType === 'multi' && (
                <>
                  <a
                    onClick={() => {
                      handleSyncData(record);
                    }}
                  >
                    <FormattedMessage id="setting.multilang.sync" />
                  </a>
                  <a
                    onClick={() => {
                      handleLoginAdmin(record);
                    }}
                  >
                    <FormattedMessage id="setting.multilang.login" />
                  </a>
                </>
              )}
              {siteType === 'single' && (
                <a
                  onClick={() => {
                    handlePrewarm(record);
                  }}
                >
                  <FormattedMessage id="plugin.multilang.prewarm.action" />
                </a>
              )}
              <a
                className="text-red"
                onClick={() => {
                  handleRemoveItem(record);
                }}
              >
                <FormattedMessage id="setting.system.delete" />
              </a>
            </>
          ) : (
            <Tag>
              <FormattedMessage id="plugin.multilang.is-main" />
            </Tag>
          )}
        </Space>
      ),
    },
  ];

  return (
    <PageContainer
      extra={
        prewarmTask ? (
          <Button size="small" onClick={() => setPrewarmVisible(true)}>
            {prewarmTask.finished
              ? intl.formatMessage({ id: 'plugin.multilang.prewarm.done' })
              : `${intl.formatMessage({
                  id: 'plugin.multilang.prewarm.title',
                })} ${prewarmTask.percent || 0}%`}
          </Button>
        ) : null
      }
    >
      <Card
        activeTabKey={activeTabKey}
        onTabChange={(tabKey) => {
          setActiveTabKey(tabKey);
          setVisitedTabs((prev) =>
            prev.includes(tabKey) ? prev : [...prev, tabKey],
          );
        }}
        tabList={[
          {
            key: 'setting',
            label: intl.formatMessage({ id: 'plugin.multilang.setting' }),
          },
          {
            key: 'sites',
            label: intl.formatMessage({ id: 'plugin.multilang.sites' }),
          },
        ]}
      >
        {fetched && visitedTabs.includes('setting') && (
          <div style={{ display: activeTabKey === 'setting' ? 'block' : 'none' }}>
          <ProForm
            onFinish={onSubmit}
            initialValues={limiterSetting}
            formRef={formRef}
          >
            <ProFormRadio.Group
              name={'open'}
              label={intl.formatMessage({
                id: 'plugin.multilang.open.name',
              })}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'plugin.multilang.open.false',
                  }),
                  value: false,
                },
                {
                  label: intl.formatMessage({
                    id: 'plugin.multilang.open.true',
                  }),
                  value: true,
                },
              ]}
              extra={intl.formatMessage({
                id: 'plugin.multilang.open.description',
              })}
            />
            <ProFormRadio.Group
              name="site_type"
              label={intl.formatMessage({
                id: 'plugin.multilang.site-type',
              })}
              options={[
                {
                  value: 'multi',
                  label: intl.formatMessage({
                    id: 'plugin.multilang.site-type.domain',
                  }),
                },
                {
                  value: 'single',
                  label: intl.formatMessage({
                    id: 'plugin.multilang.site-type.direction',
                  }),
                },
              ]}
              fieldProps={{
                onChange: (e) => {
                  setSiteType(e.target.value);
                },
              }}
              extra={intl.formatMessage({
                id: 'plugin.multilang.site-type.description',
              })}
            />
            <ProFormRadio.Group
              name="type"
              label={intl.formatMessage({
                id: 'plugin.multilang.type',
              })}
              options={[
                {
                  value: 'domain',
                  label: intl.formatMessage({
                    id: 'plugin.multilang.type.domain',
                  }),
                },
                {
                  value: 'directory',
                  label: intl.formatMessage({
                    id: 'plugin.multilang.type.direction',
                  }),
                },
                {
                  value: 'same',
                  label: intl.formatMessage({
                    id: 'plugin.multilang.type.same-url',
                  }),
                },
              ]}
              fieldProps={{
                onChange: (e) => {
                  setShowType(e.target.value);
                },
              }}
              extra={intl.formatMessage({
                id: 'plugin.multilang.type.description',
              })}
            />
            {showType === 'directory' && (
              <ProFormRadio.Group
                name="show_main_dir"
                label={intl.formatMessage({
                  id: 'plugin.multilang.show_main_dir',
                })}
                options={[
                  {
                    value: false,
                    label: intl.formatMessage({
                      id: 'plugin.multilang.auto_translate.false',
                    }),
                  },
                  {
                    value: true,
                    label: intl.formatMessage({
                      id: 'plugin.multilang.auto_translate.true',
                    }),
                  },
                ]}
                extra={intl.formatMessage({
                  id: 'plugin.multilang.show_main_dir.description',
                })}
              />
            )}
            <ProFormSelect
              name="default_language"
              label={intl.formatMessage({
                id: 'plugin.multilang.default_language',
              })}
              style={{ width: '100%' }}
              options={supportLanguages.map((item) => {
                return {
                  label: item.label,
                  value: item.value,
                };
              })}
            />
            <ProFormRadio.Group
              name="auto_translate"
              label={intl.formatMessage({
                id: 'plugin.multilang.auto_translate',
              })}
              options={[
                {
                  value: false,
                  label: intl.formatMessage({
                    id: 'plugin.multilang.auto_translate.false',
                  }),
                },
                {
                  value: true,
                  label: intl.formatMessage({
                    id: 'plugin.multilang.auto_translate.true',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'plugin.multilang.auto_translate.description',
              })}
            />
            <div
              className="link mb-normal"
              style={{ marginTop: 8 }}
              onClick={() => {
                history.push('/setting/ai?tab=translate');
              }}
            >
              <FormattedMessage id="plugin.multilang.go-translate-config" />
            </div>
          </ProForm>
          </div>
        )}
        {fetched && visitedTabs.includes('sites') && (
          <div style={{ display: activeTabKey === 'sites' ? 'block' : 'none' }}>
          <ProTable<any>
            rowKey="language"
            search={false}
            actionRef={actionRef}
            toolBarRender={() => [
              siteType === 'single' && (
                <>
                  <Button
                    key="manage"
                    onClick={() => {
                      setTextLogVisible(true);
                    }}
                  >
                    <FormattedMessage id="plugin.multilang.text-log.manage" />
                  </Button>
                  <Button
                    key="cache"
                    onClick={() => {
                      setCacheVisible(true);
                    }}
                  >
                    <FormattedMessage id="plugin.multilang.translate-cache" />
                  </Button>
                  <Button
                    key="log"
                    onClick={() => {
                      setHistoryVisible(true);
                    }}
                  >
                    <FormattedMessage id="plugin.multilang.translate-log" />
                  </Button>
                </>
              ),
              limiterSetting.open && (
                <Button
                  key="add"
                  onClick={() => {
                    handleAddSite();
                  }}
                >
                  <FormattedMessage id="plugin.multilang.add" />
                </Button>
              ),
            ]}
            tableAlertRender={false}
            tableAlertOptionRender={false}
            request={async (params) => {
              const res = await pluginGetMultiLangSites(params);
              setMultiSites(res.data || []);
              setDefaultSite(res.data?.[0] || {});
              return res;
            }}
            columns={columns}
            pagination={false}
          />
          </div>
        )}
      </Card>
      {editVisible && (
        <ModalForm
          width={550}
          title={intl.formatMessage({
            id: 'plugin.multilang.edit',
          })}
          open={editVisible}
          initialValues={currentSite}
          layout="horizontal"
          onOpenChange={(flag) => {
            setEditVisible(flag);
          }}
          onFinish={onSubmitSite}
        >
          {siteType === 'multi' && (
            <ProFormSelect
              label={intl.formatMessage({
                id: 'plugin.multilang.select',
              })}
              disabled={currentSite.is_main}
              showSearch
              name="id"
              request={async () => {
                const res = await pluginGetMultiLangValidSites({});
                const data = res.data.map((item: any) => {
                  return {
                    label: item.name + '(ID:' + item.id + ')',
                    value: item.id,
                    disabled: item.parent_id > 0 || item.status !== true,
                  };
                });
                data.push({
                  label: intl.formatMessage({
                    id: 'plugin.multilang.add',
                  }),
                  value: 0,
                });
                return data;
              }}
              fieldProps={{
                onSelect: handleSelectSite,
              }}
              extra={intl.formatMessage({
                id: 'plugin.multilang.select.description',
              })}
            />
          )}
          {siteType === 'single' && (
            <ProFormText
              name={'base_url'}
              label={intl.formatMessage({
                id: 'plugin.multilang.base_url.name',
              })}
              extra={intl.formatMessage({
                id: 'plugin.multilang.base_url.description',
              })}
            />
          )}
          {siteType === 'single' && (
            <ProFormSelect
              name="timezone"
              label={intl.formatMessage({
                id: 'plugin.multilang.timezone',
              })}
              extra={intl.formatMessage({
                id: 'plugin.multilang.timezone-description',
              })}
              fieldProps={{
                showSearch: true,
                optionFilterProp: 'label',
              }}
              request={async () =>
                getTimezoneOptions(currentSite.timezone || defaultSite.timezone)
              }
            />
          )}
          <ProFormSelect
            name="language"
            label={intl.formatMessage({
              id: 'plugin.multilang.language',
            })}
            disabled={currentSite.is_main}
            style={{ width: '100%' }}
            showSearch
            fieldProps={{
              onSearch: handleSearchLang,
              onChange: handleChangeLanguage,
            }}
            options={langOptions}
          />
          <ProFormText
            label={intl.formatMessage({ id: 'plugin.multilang.icon' })}
          >
            {currentSite.language_icon ? (
              <div className="ant-upload-item">
                <Image
                  preview={{
                    src: currentSite.language_icon,
                  }}
                  src={currentSite.language_icon}
                />
                <span className="delete" onClick={handleCleanLogo}>
                  <DeleteOutlined />
                </span>
              </div>
            ) : (
              <div className="ant-upload-item">
                <Avatar size={100} style={{ fontSize: 48 }}>
                  {getLanguageIcon(currentSite.language)}
                </Avatar>
              </div>
            )}
            <AttachmentSelect
              onSelect={handleSelectImage}
              open={false}
              multiple={false}
            >
              <div className="ant-upload-item">
                <div className="add">
                  <PlusOutlined />
                  <div style={{ marginTop: 8 }}>
                    <FormattedMessage id="setting.system.upload" />
                  </div>
                </div>
              </div>
            </AttachmentSelect>
          </ProFormText>
        </ModalForm>
      )}
      {addNewSiteVisible && (
        <WebsiteForm
          onCancel={() => setAddNewSiteVisible(false)}
          onSubmit={onSubmitNewSite}
          open={addNewSiteVisible}
          website={{
            status: 1,
            mysql: { use_default: true },
            initialed: false,
          }}
          rootPath={defaultSite.root_path}
        />
      )}
      {task !== null && (
        <Modal
          title={intl.formatMessage({ id: 'plugin.multilang.syncing' })}
          open={true}
          footer={null}
        >
          <div className="task-progress">
            <Progress percent={task.finished ? 100 : task.percent}>
              {task.finish_count}/{task.total_count}
            </Progress>
          </div>
          <div className="task-message">{task.message}</div>
        </Modal>
      )}
      {historyVisible && (
        <TranslateHtmlLog
          open={historyVisible}
          onCancel={() => setHistoryVisible(false)}
        />
      )}
      {cacheVisible && (
        <TranslateHtmlCache
          open={cacheVisible}
          onCancel={() => setCacheVisible(false)}
        />
      )}
      <Modal
        open={syncConfirmVisible}
        title={intl.formatMessage({
          id: 'plugin.multilang.sync.confirm',
        })}
        onCancel={() => setSyncConfirmVisible(false)}
        footer={[
          <Button key="cancel" onClick={() => setSyncConfirmVisible(false)}>
            <FormattedMessage id="plugin.multilang.sync.cancel" />
          </Button>,
          <Button key="full" onClick={() => syncSiteData(true)}>
            <FormattedMessage id="plugin.multilang.sync.all" />
          </Button>,
          <Button
            key="incremental"
            type="primary"
            onClick={() => syncSiteData(false)}
          >
            <FormattedMessage id="plugin.multilang.sync.addon" />
          </Button>,
        ]}
      >
        <FormattedMessage id="plugin.multilang.sync.content" />
      </Modal>
      <Modal
        open={prewarmConfirmVisible}
        title={intl.formatMessage({ id: 'plugin.multilang.prewarm.action' })}
        onCancel={() => setPrewarmConfirmVisible(false)}
        footer={[
          <Button key="cancel" onClick={() => setPrewarmConfirmVisible(false)}>
            <FormattedMessage id="plugin.multilang.sync.cancel" />
          </Button>,
          <Button key="start" type="primary" onClick={startPrewarm}>
            <FormattedMessage id="plugin.multilang.prewarm.start" />
          </Button>,
        ]}
      >
        <div>
          {intl.formatMessage(
            { id: 'plugin.multilang.prewarm.confirm' },
            { lang: prewarmSite?.language || '' },
          )}
        </div>
        <div style={{ marginTop: 8 }}>
          <FormattedMessage id="plugin.multilang.prewarm.tip" />
        </div>
        <Checkbox
          checked={prewarmForce}
          onChange={(e) => setPrewarmForce(e.target.checked)}
          style={{ marginTop: 12 }}
        >
          <FormattedMessage id="plugin.multilang.prewarm.force" />
        </Checkbox>
      </Modal>
      {prewarmVisible && (
        <Modal
          open={true}
          title={intl.formatMessage({ id: 'plugin.multilang.prewarm.title' })}
          maskClosable={false}
          onCancel={() => {
            // 任务在服务端继续跑，关闭只收起弹窗；轮询保留，
            // 页面顶部的按钮可以随时重新打开查看进度。
            setPrewarmVisible(false);
          }}
          footer={[
            <Button
              key="close"
              type="primary"
              onClick={() => {
                setPrewarmVisible(false);
              }}
            >
              <FormattedMessage id="plugin.multilang.prewarm.close" />
            </Button>,
          ]}
        >
          <Progress
            percent={prewarmTask?.finished ? 100 : prewarmTask?.percent || 0}
          />
          <div className="task-message">{prewarmTask?.message || ''}</div>
          {prewarmTask?.error_count > 0 && (
            <Alert
              style={{ marginTop: 12 }}
              type="warning"
              showIcon
              message={intl.formatMessage(
                { id: 'plugin.multilang.prewarm.errors' },
                { count: prewarmTask.error_count },
              )}
              description={
                <ul style={{ margin: 0, paddingLeft: 20 }}>
                  {(prewarmTask.errors || []).map((item: string, i: number) => (
                    <li key={i}>{item}</li>
                  ))}
                </ul>
              }
            />
          )}
          {prewarmTask?.finished && prewarmTask?.error_count === 0 && (
            <div style={{ marginTop: 12 }}>
              <FormattedMessage id="plugin.multilang.prewarm.done" />
            </div>
          )}
        </Modal>
      )}
      {textLogVisible && (
        <TranslateTextLog
          open={textLogVisible}
          onCancel={() => setTextLogVisible(false)}
        />
      )}
      <VipModal />
    </PageContainer>
  );
};

export default PluginMultiLang;
