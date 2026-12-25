import NewContainer from '@/components/NewContainer';
import {
  pluginBackupCleanup,
  pluginBackupData,
  pluginBackupDelete,
  pluginBackupImport,
  pluginBackupRemark,
  pluginBackupRestore,
  pluginGetBackupList,
  pluginGetBackupOss,
  pluginGetBackupSchedule,
  pluginGetBackupStatus,
  pluginPreviewBackupSchedule,
  pluginSaveBackupOss,
  pluginSaveBackupSchedule,
  pluginTestBackupOss,
} from '@/services';
import config from '@/services/config';
import { calculateFileMd5, sizeFormat } from '@/utils';
import { getSessionStore, getStore } from '@/utils/store';
import { ActionType, ProColumns, ProTable } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Progress,
  Radio,
  Select,
  Space,
  Switch,
  Tag,
  TimePicker,
  Upload,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';
import StorageCredentialsFields from '../components/StorageCredentialsFields';

let running = false;
let intXhr: any = null;

const PluginBackup: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const [form] = Form.useForm();
  const [task, setTask] = useState<any>(null);
  const [newKey, setNewKey] = useState<string>('');
  const [schedule, setSchedule] = useState<any>(null);
  const [frequency, setFrequency] = useState<string>('daily');
  const [previewRuns, setPreviewRuns] = useState<number[]>([]);
  const [savingSchedule, setSavingSchedule] = useState<boolean>(false);
  const [ossForm] = Form.useForm();
  const [ossConfig, setOssConfig] = useState<any>(null);
  const [ossType, setOssType] = useState<string>('');
  const [savingOss, setSavingOss] = useState<boolean>(false);
  const [testingOss, setTestingOss] = useState<boolean>(false);

  let cleanUploads = false;
  const intl = useIntl();

  const parseBackupTime = (value?: string) => {
    const [h, m] = (value || '02:00').split(':').map(Number);
    return dayjs()
      .hour(h || 0)
      .minute(m || 0)
      .second(0)
      .millisecond(0);
  };

  const loadSchedule = async () => {
    const res = await pluginGetBackupSchedule();
    const data = res.data;
    if (!data) return;
    setSchedule(data);
    const cfg = data.config || {};
    const freq = cfg.frequency || 'daily';
    setFrequency(freq);
    setPreviewRuns([]);
    form.setFieldsValue({
      enabled: !!cfg.enabled,
      frequency: freq,
      time_of_day: parseBackupTime(cfg.time_of_day),
      weekday: cfg.weekday || 1,
      month_day: cfg.month_day || 1,
      cron_expr: cfg.cron_expr || '',
      retention_count: cfg.retention_count ?? 0,
      remark_prefix: cfg.remark_prefix || '',
    });
  };

  const buildSchedulePayload = (values: any) => {
    const payload: any = {
      enabled: !!values.enabled,
      frequency: values.frequency || 'daily',
      retention_count: values.retention_count ?? 0,
      remark_prefix: values.remark_prefix || '',
    };
    if (payload.frequency === 'cron') {
      payload.cron_expr = values.cron_expr || '';
    } else {
      payload.time_of_day = values.time_of_day
        ? values.time_of_day.format('HH:mm')
        : '02:00';
      if (payload.frequency === 'weekly') {
        payload.weekday = values.weekday || 1;
      }
      if (payload.frequency === 'monthly') {
        payload.month_day = values.month_day || 1;
      }
    }
    return payload;
  };

  const loadOss = async () => {
    const res = await pluginGetBackupOss();
    const data = res.data || {};
    setOssConfig(data);
    setOssType(data.storage_type || '');
    ossForm.setFieldsValue(data);
  };

  const buildOssPayload = (values: any) => {
    const payload: any = { ...values };
    delete payload.last_test_at;
    delete payload.last_test_status;
    delete payload.last_test_message;
    return payload;
  };

  const handleSaveOss = async (values: any) => {
    setSavingOss(true);
    try {
      const res = await pluginSaveBackupOss(buildOssPayload(values));
      message.success(res.msg);
      await loadOss();
    } catch (err: any) {
      message.info(
        err?.msg ||
          err?.message ||
          intl.formatMessage({ id: 'plugin.backup.oss.invalid' }),
      );
    } finally {
      setSavingOss(false);
    }
  };

  const handleTestOss = async () => {
    setTestingOss(true);
    try {
      const values = await ossForm.validateFields();
      await pluginSaveBackupOss(buildOssPayload(values));
      const res = await pluginTestBackupOss();
      message.success(res.msg);
      await loadOss();
    } catch (err: any) {
      message.info(
        err?.msg ||
          err?.message ||
          intl.formatMessage({ id: 'plugin.backup.oss.testFailed' }),
      );
      await loadOss();
    } finally {
      setTestingOss(false);
    }
  };

  const syncTask = async () => {
    pluginGetBackupStatus().then((res) => {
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
    });
  };

  const onTabChange = (key: string) => {
    running = false;
    clearInterval(intXhr);
    // 定时查询task
    intXhr = setInterval(() => {
      syncTask();
    }, 1000);

    setNewKey(key);
    loadSchedule();
    loadOss();
  };

  useEffect(() => {
    // 进入页面的时候查询一次task
    syncTask();
    loadSchedule();
    loadOss();
    // 定时查询task
    intXhr = setInterval(() => {
      syncTask();
    }, 1000);
    return () => {
      running = false;
      clearInterval(intXhr);
    };
  }, []);

  const handleSaveSchedule = async (values: any) => {
    setSavingSchedule(true);
    try {
      const res = await pluginSaveBackupSchedule(buildSchedulePayload(values));
      message.success(res.msg);
      await loadSchedule();
    } catch (err: any) {
      message.info(err?.msg || err?.message || intl.formatMessage({ id: 'plugin.backup.schedule.invalid' }));
    } finally {
      setSavingSchedule(false);
    }
  };

  const handlePreviewSchedule = async () => {
    try {
      const values = await form.validateFields();
      const res = await pluginPreviewBackupSchedule({
        ...buildSchedulePayload(values),
        count: 3,
      });
      setPreviewRuns(res.data || []);
    } catch (err: any) {
      message.info(err?.msg || err?.message || intl.formatMessage({ id: 'plugin.backup.schedule.invalid' }));
    }
  };

  const handleBackupData = async () => {
    if (running) {
      return;
    }

    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.backup.confirm' }),
      onOk: () => {
        running = true;
        const hide = message.loading(
          intl.formatMessage({ id: 'plugin.backup.backuping' }),
          0,
        );
        pluginBackupData({})
          .then((res) => {
            message.info(res.msg);
            loadSchedule();
            // 马上执行一遍
            intXhr = setInterval(() => {
              syncTask();
            }, 1000);
          })
          .finally(() => {
            hide();
          });
      },
    });
  };

  const handleBackupRestore = async (record: any) => {
    if (running) {
      return;
    }
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.backup.restore.confirm' }),
      content: intl.formatMessage({ id: 'plugin.backup.restore.content' }),
      onOk: () => {
        running = true;
        const hide = message.loading(
          intl.formatMessage({ id: 'plugin.backup.restoring' }),
          0,
        );
        pluginBackupRestore(record)
          .then(async (res) => {
            message.info(res.msg);
            // 马上执行一遍
            intXhr = setInterval(() => {
              syncTask();
            }, 1000);
          })
          .finally(() => {
            hide();
          });
      },
    });
  };

  const handleDelete = (row: any) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.backup.delete.confirm' }),
      onOk: () => {
        pluginBackupDelete(row).then((res) => {
          message.info(res.msg);
          actionRef.current?.reload();
        });
      },
    });
  };

  const handleRemark = (record: any) => {
    let remark = record.remark || '';
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.backup.remark.title' }),
      content: (
        <Input.TextArea
          rows={3}
          defaultValue={remark}
          onChange={(e) => {
            remark = e.target.value;
          }}
          placeholder={intl.formatMessage({
            id: 'plugin.backup.remark.placeholder',
          })}
        />
      ),
      onOk: () => {
        return pluginBackupRemark({
          name: record.name,
          remark: remark,
        }).then((res) => {
          message.info(res.msg);
          actionRef.current?.reload();
        });
      },
    });
  };

  const handleDownloadBackup = (record: any) => {
    // 使用浏览器原生下载（window.open），避免大文件全量缓冲到内存。
    // 认证 token 通过 query string 传递，后端 ParseAdminToken 已支持 fallback。
    const token = getSessionStore('adminToken') || getStore('adminToken') || '';
    const siteId = getSessionStore('site-id') || '';
    const params = new URLSearchParams({
      name: record.name,
      token,
      site_id: siteId,
    });
    const url = `${config.baseUrl}/plugin/backup/export?${params.toString()}`;
    window.open(url, '_blank');
  };

  const handleUploadFile = async (e: any) => {
    const formData = new FormData();
    let hide = message.loading({
      content: intl.formatMessage({
        id: 'setting.system.submitting',
      }),
      duration: 0,
      key: 'uploading',
    });
    const size = e.file.size;
    const md5Value = await calculateFileMd5(e.file);
    const chunkSize = 2 * 1024 * 1024; // 每个分片大小 2MB
    const totalChunks = Math.ceil(size / chunkSize);
    formData.append('file_name', e.file.name);
    formData.append('md5', md5Value as string);
    if (totalChunks > 1) {
      // 大于 chunkSize 的，使用分片上传
      formData.append('chunks', totalChunks + '');
      for (let i = 0; i < totalChunks; i++) {
        const chunk = e.file.slice(i * chunkSize, (i + 1) * chunkSize);
        chunk.name = e.file.name;
        chunk.uid = e.file.uid;
        formData.set('chunk', i + '');
        formData.set('file', chunk);
        try {
          const res = await pluginBackupImport(formData);
          if (res.code !== 0) {
            message.info(res.msg);
            hide();
          } else {
            hide = message.loading({
              content:
                intl.formatMessage({
                  id: 'setting.system.submitting',
                }) +
                ' - ' +
                Math.ceil(((i + 1) * 100) / totalChunks) +
                '%',
              duration: 0,
              key: 'uploading',
            });
            if (res.data) {
              // 上传完成
              hide();
              message.info(
                res.msg ||
                  intl.formatMessage({
                    id: 'setting.system.upload-success',
                  }),
              );
              actionRef.current?.reload();
            }
          }
        } catch (err) {
          hide();
          message.info('upload failed');
        }
      }
    } else {
      // 小于 chunkSize 的，直接上传
      formData.append('file', e.file);
      pluginBackupImport(formData)
        .then((res) => {
          message.success(res.msg);
          actionRef.current?.reload();
        })
        .finally(() => {
          hide();
        });
    }
  };

  const onChangeData = (e: any) => {
    cleanUploads = e.target.value;
  };

  const handleCleanup = async () => {
    if (running) {
      return;
    }
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.backup.cleanup.confirm' }),
      content: (
        <div>
          <p>{intl.formatMessage({ id: 'plugin.backup.cleanup.tips1' })}</p>
          <p>{intl.formatMessage({ id: 'plugin.backup.cleanup.tips2' })}</p>
          <Radio.Group onChange={onChangeData}>
            <Radio value={false}>
              {intl.formatMessage({ id: 'plugin.backup.cleanup.upload.false' })}
            </Radio>
            <Radio value={true}>
              {intl.formatMessage({ id: 'plugin.backup.cleanup.upload.true' })}
            </Radio>
          </Radio.Group>
        </div>
      ),
      onOk: () => {
        running = true;
        const hide = message.loading(
          intl.formatMessage({ id: 'plugin.backup.cleaning' }),
          0,
        );
        pluginBackupCleanup({
          clean_uploads: cleanUploads,
        })
          .then((res) => {
            message.success(res.msg);
          })
          .finally(() => {
            hide();
            running = false;
          });
      },
    });
  };

  const columns: ProColumns<any>[] = [
    {
      title: intl.formatMessage({ id: 'plugin.backup.time' }),
      hideInSearch: true,
      dataIndex: 'last_mod',
      render: (item) => {
        if (`${item}` === '0') {
          return false;
        }
        return dayjs((item as number) * 1000).format('YYYY-MM-DD HH:mm');
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.backup.name' }),
      dataIndex: 'name',
    },
    {
      title: intl.formatMessage({ id: 'plugin.backup.format' }),
      dataIndex: 'name',
      width: 80,
      render: (_, record) => {
        if (record.name.endsWith('.zip')) {
          return <Tag color="blue">ZIP</Tag>;
        }
        return <Tag>SQL</Tag>;
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.backup.remark' }),
      dataIndex: 'remark',
      width: 180,
      ellipsis: true,
      render: (text, record) => (
        <Space size={4}>
          {record.trigger === 'schedule' && (
            <Tag color="green">
              <FormattedMessage id="plugin.backup.schedule.autoTag" />
            </Tag>
          )}
          {record.location === 'both' && (
            <Tag color="blue">
              <FormattedMessage id="plugin.backup.oss.synced" />
            </Tag>
          )}
          {record.location === 'oss' && (
            <Tag color="purple">
              <FormattedMessage id="plugin.backup.oss.only" />
            </Tag>
          )}
          <span>{text || <span style={{ color: '#999' }}>-</span>}</span>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({ id: 'plugin.backup.size' }),
      dataIndex: 'size',
      render: (item) => {
        return sizeFormat(item as number);
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      valueType: 'option',
      render: (_, record) => (
        <Space size={20}>
          <a
            key="edit"
            onClick={() => {
              handleBackupRestore(record);
            }}
          >
            <FormattedMessage id="plugin.backup.restore" />
          </a>
          <a
            key="edit"
            onClick={() => {
              handleDownloadBackup(record);
            }}
          >
            <FormattedMessage id="plugin.backup.download" />
          </a>
          <a
            onClick={() => {
              handleRemark(record);
            }}
          >
            <FormattedMessage id="plugin.backup.remark.edit" />
          </a>
          <a
            onClick={() => {
              handleDelete(record);
            }}
          >
            <FormattedMessage id="setting.system.delete" />
          </a>
        </Space>
      ),
    },
  ];

  return (
    <NewContainer onTabChange={(key) => onTabChange(key)}>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 20 }}
        message={
          <FormattedMessage id="plugin.backup.notice.title" />
        }
        description={
          <div>
            <p>
              <FormattedMessage id="plugin.backup.notice.cross-engine" />
            </p>
            <p>
              <FormattedMessage id="plugin.backup.notice.legacy" />
            </p>
            <p>
              <FormattedMessage id="plugin.backup.notice.overwrite" />
            </p>
          </div>
        }
      />
      <Card
        size="small"
        title={<FormattedMessage id="plugin.backup.schedule.title" />}
        style={{ marginBottom: 20 }}
        extra={
          schedule && (
            <Space size={12}>
              <span>
                <FormattedMessage id="plugin.backup.schedule.freeSpace" />:{' '}
                {sizeFormat(schedule.free_space)}
              </span>
              <span>
                <FormattedMessage id="plugin.backup.schedule.estimated" />:{' '}
                {sizeFormat(schedule.estimated_size)}
              </span>
              <span>
                <FormattedMessage id="plugin.backup.schedule.minFree" />:{' '}
                {sizeFormat(schedule.min_free_bytes)}
              </span>
            </Space>
          )
        }
      >
        {schedule && !schedule.can_backup && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 16 }}
            message={schedule.space_message}
          />
        )}
        {schedule?.config?.last_run_at > 0 && (
          <div style={{ marginBottom: 12, color: '#666' }}>
            <FormattedMessage id="plugin.backup.schedule.lastRun" />:{' '}
            {dayjs(schedule.config.last_run_at * 1000).format('YYYY-MM-DD HH:mm')}
            {' · '}
            {schedule.config.last_run_status === 'success'
              ? intl.formatMessage({ id: 'plugin.backup.schedule.success' })
              : schedule.config.last_run_status === 'failed'
                ? intl.formatMessage({ id: 'plugin.backup.schedule.failed' })
                : intl.formatMessage({ id: 'plugin.backup.schedule.running' })}
            {schedule.config.last_run_message
              ? ` (${schedule.config.last_run_message})`
              : ''}
          </div>
        )}
        <Form form={form} layout="vertical" onFinish={handleSaveSchedule}>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0 16px' }}>
            <Form.Item
              name="enabled"
              label={<FormattedMessage id="plugin.backup.schedule.enabled" />}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="frequency"
              label={<FormattedMessage id="plugin.backup.schedule.frequency" />}
            >
              <Select
                style={{ width: 140 }}
                onChange={(v) => setFrequency(v)}
                options={[
                  {
                    value: 'daily',
                    label: intl.formatMessage({ id: 'plugin.backup.schedule.daily' }),
                  },
                  {
                    value: 'weekly',
                    label: intl.formatMessage({ id: 'plugin.backup.schedule.weekly' }),
                  },
                  {
                    value: 'monthly',
                    label: intl.formatMessage({ id: 'plugin.backup.schedule.monthly' }),
                  },
                  {
                    value: 'cron',
                    label: intl.formatMessage({ id: 'plugin.backup.schedule.cron' }),
                  },
                ]}
              />
            </Form.Item>
            {frequency !== 'cron' && (
              <Form.Item
                name="time_of_day"
                label={<FormattedMessage id="plugin.backup.schedule.time" />}
              >
                <TimePicker format="HH:mm" allowClear={false} />
              </Form.Item>
            )}
            {frequency === 'weekly' && (
              <Form.Item
                name="weekday"
                label={<FormattedMessage id="plugin.backup.schedule.weekday" />}
              >
                <Select
                  style={{ width: 110 }}
                  options={[1, 2, 3, 4, 5, 6, 7].map((d) => ({
                    value: d,
                    label: intl.formatMessage({
                      id: `plugin.backup.schedule.weekday.${d}`,
                    }),
                  }))}
                />
              </Form.Item>
            )}
            {frequency === 'monthly' && (
              <Form.Item
                name="month_day"
                label={<FormattedMessage id="plugin.backup.schedule.monthDay" />}
              >
                <InputNumber min={1} max={31} />
              </Form.Item>
            )}
            {frequency === 'cron' && (
              <Form.Item
                name="cron_expr"
                label={<FormattedMessage id="plugin.backup.schedule.cronExpr" />}
                tooltip={<FormattedMessage id="plugin.backup.schedule.cronTip" />}
              >
                <Input style={{ width: 200 }} placeholder="0 2 * * *" />
              </Form.Item>
            )}
            <Form.Item
              name="retention_count"
              label={<FormattedMessage id="plugin.backup.schedule.retention" />}
              tooltip={<FormattedMessage id="plugin.backup.schedule.retentionTip" />}
            >
              <InputNumber
                min={0}
                max={365}
                addonAfter={<FormattedMessage id="plugin.backup.schedule.copies" />}
              />
            </Form.Item>
            <Form.Item
              name="remark_prefix"
              label={<FormattedMessage id="plugin.backup.schedule.remarkPrefix" />}
            >
              <Input style={{ width: 180 }} placeholder="自动备份" />
            </Form.Item>
          </div>
          <Space>
            <Button type="primary" htmlType="submit" loading={savingSchedule}>
              <FormattedMessage id="plugin.backup.schedule.save" />
            </Button>
            <Button onClick={handlePreviewSchedule}>
              <FormattedMessage id="plugin.backup.schedule.preview" />
            </Button>
            {previewRuns.length > 0 && (
              <span style={{ color: '#666' }}>
                <FormattedMessage id="plugin.backup.schedule.nextRuns" />:{' '}
                {previewRuns
                  .map((ts) => dayjs(ts * 1000).format('YYYY-MM-DD HH:mm'))
                  .join(' / ')}
              </span>
            )}
          </Space>
        </Form>
      </Card>
      <Card
        size="small"
        title={<FormattedMessage id="plugin.backup.oss.title" />}
        style={{ marginBottom: 20 }}
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          message={<FormattedMessage id="plugin.backup.oss.privateTip" />}
        />
        {ossConfig?.last_test_at > 0 && (
          <div style={{ marginBottom: 12, color: '#666' }}>
            <FormattedMessage id="plugin.backup.oss.lastTest" />:{' '}
            {dayjs(ossConfig.last_test_at * 1000).format('YYYY-MM-DD HH:mm')}
            {' · '}
            {ossConfig.last_test_status === 'success'
              ? intl.formatMessage({ id: 'plugin.backup.oss.testSuccess' })
              : `${intl.formatMessage({ id: 'plugin.backup.oss.testFailed' })} (${ossConfig.last_test_message || ''})`}
          </div>
        )}
        <Form form={ossForm} layout="vertical" onFinish={handleSaveOss}>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0 16px' }}>
            <Form.Item
              name="enabled"
              label={<FormattedMessage id="plugin.backup.oss.enabled" />}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="storage_type"
              label={<FormattedMessage id="plugin.backup.oss.type" />}
            >
              <Select
                style={{ width: 160 }}
                onChange={(v) => setOssType(v)}
                options={[
                  { value: '', label: intl.formatMessage({ id: 'plugin.backup.oss.type.none' }) },
                  { value: 'aliyun', label: '阿里云 OSS' },
                  { value: 'tencent', label: '腾讯云 COS' },
                  { value: 'qiniu', label: '七牛云' },
                  { value: 'upyun', label: '又拍云' },
                  { value: 'google', label: 'Google Cloud Storage' },
                  { value: 'awss3', label: 'Amazon S3' },
                  { value: 'r2', label: 'Cloudflare R2' },
                  { value: 'ftp', label: 'FTP' },
                  { value: 'ssh', label: 'SFTP / SSH' },
                ]}
              />
            </Form.Item>
            <Form.Item
              name="keep_local"
              label={<FormattedMessage id="plugin.backup.oss.keepLocal" />}
              valuePropName="checked"
              tooltip={<FormattedMessage id="plugin.backup.oss.keepLocalTip" />}
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="path_prefix"
              label={<FormattedMessage id="plugin.backup.oss.pathPrefix" />}
              tooltip={<FormattedMessage id="plugin.backup.oss.pathPrefixTip" />}
            >
              <Input style={{ width: 220 }} placeholder="anqicms-backup/" />
            </Form.Item>
          </div>
          <StorageCredentialsFields storageType={ossType} showDivider={false} />
          <Space>
            <Button type="primary" htmlType="submit" loading={savingOss}>
              <FormattedMessage id="plugin.backup.oss.save" />
            </Button>
            <Button onClick={handleTestOss} loading={testingOss}>
              <FormattedMessage id="plugin.backup.oss.test" />
            </Button>
            <span style={{ color: '#999' }}>
              <FormattedMessage id="plugin.backup.oss.secretTip" />
            </span>
          </Space>
        </Form>
      </Card>
      <ProTable<any>
        key={newKey}
        actionRef={actionRef}
        rowKey="id"
        toolBarRender={() => [
          <Button type="primary" key="add" onClick={() => handleBackupData()}>
            <FormattedMessage id="plugin.backup.new" />
          </Button>,
          <Upload
            key="upload"
            name="file"
            className="logo-uploader"
            showUploadList={false}
            accept=".zip,.sql"
            customRequest={handleUploadFile}
          >
            <Button type="primary">
              <FormattedMessage id="plugin.backup.import" />
            </Button>
          </Upload>,
          <Button key="clean" onClick={() => handleCleanup()}>
            <FormattedMessage id="plugin.backup.cleanup" />
          </Button>,
        ]}
        search={false}
        tableAlertOptionRender={false}
        request={(params) => {
          return pluginGetBackupList(params);
        }}
        columnsState={{
          persistenceKey: 'backup-table',
          persistenceType: 'localStorage',
        }}
        columns={columns}
        rowSelection={false}
        pagination={{
          showSizeChanger: true,
        }}
        summary={() => (
          <tr>
            <td colSpan={6}>
              <div style={{ marginTop: 10 }}>
                <FormattedMessage id="plugin.backup.tips" />
              </div>
            </td>
          </tr>
        )}
      />
      {task !== null && (
        <Modal
          title={
            task.type === 'backup'
              ? intl.formatMessage({ id: 'plugin.backup.new' })
              : intl.formatMessage({ id: 'plugin.backup.restore' })
          }
          open={true}
          footer={null}
        >
          <div className="task-progress">
            <Progress percent={task.finished ? 100 : task.percent} />
          </div>
          <div className="task-message">{task.message}</div>
        </Modal>
      )}
    </NewContainer>
  );
};

export default PluginBackup;
