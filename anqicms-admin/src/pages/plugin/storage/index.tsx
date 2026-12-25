import NewContainer from '@/components/NewContainer';
import { useVipModal } from '@/components/vipModal';
import {
  pluginGetStorage,
  pluginSaveStorage,
  pluginStorageUploadFile,
} from '@/services';
import {
  ProForm,
  ProFormRadio,
  ProFormText,
} from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { Alert, Button, Card, Divider, Upload, message } from 'antd';
import React, { useEffect, useState } from 'react';
import StorageCredentialsFields from '../components/StorageCredentialsFields';

const PluginStorage: React.FC<any> = () => {
  const { isVip, checkVip, VipModal } = useVipModal();
  const [pushSetting, setPushSetting] = useState<any>({});
  const [fetched, setFetched] = useState<boolean>(false);
  const [storageType, setStorageType] = useState<string>('local');
  const [newKey, setNewKey] = useState<string>('');
  const intl = useIntl();

  const getSetting = async () => {
    const res = await pluginGetStorage();
    let setting = res.data || {};
    setPushSetting(setting);
    setStorageType(setting.storage_type);
    setFetched(true);
  };

  const onTabChange = (key: string) => {
    getSetting().then(() => {
      setNewKey(key);
    });
  };

  useEffect(() => {
    getSetting();
  }, []);

  const changeStorageType = (e: any) => {
    setStorageType(e.target.value);
  };

  const handleUploadFile = (field: string, e: any) => {
    const formData = new FormData();
    formData.append('file', e.file);
    formData.append('name', field);
    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    pluginStorageUploadFile(formData)
      .then((res) => {
        message.success(res.msg);
        pushSetting[field] = res.data;
        setPushSetting(Object.assign({}, pushSetting));
      })
      .finally(() => {
        hide();
      });
  };

  const onSubmit = async (values: any) => {
    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    pluginSaveStorage(values)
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
  return (
    <NewContainer onTabChange={(key) => onTabChange(key)}>
      <Card key={newKey}>
        <Alert message={intl.formatMessage({ id: 'plugin.storage.tips' })} />
        <div className="center-mid-card">
          {fetched && (
            <ProForm onFinish={onSubmit} initialValues={pushSetting}>
              <Divider>
                <FormattedMessage id="plugin.storage.base" />
              </Divider>
              <ProFormRadio.Group
                name="storage_type"
                label={intl.formatMessage({ id: 'plugin.storage.type' })}
                fieldProps={{
                  onChange: changeStorageType,
                }}
                disabled={isVip === false}
                extra={
                  !isVip ? (
                    <div
                      className="link"
                      onClick={() => {
                        checkVip(() => {});
                      }}
                    >
                      <FormattedMessage id="plugin.storage.vip-tip" />
                    </div>
                  ) : null
                }
                options={[
                  {
                    value: 'local',
                    label: intl.formatMessage({
                      id: 'plugin.storage.type.local',
                    }),
                  },
                  {
                    value: 'aliyun',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.aliyun',
                    }),
                  },
                  {
                    value: 'tencent',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.tencent',
                    }),
                  },
                  {
                    value: 'qiniu',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.qiniu',
                    }),
                  },
                  {
                    value: 'upyun',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.upyun',
                    }),
                  },
                  {
                    value: 'google',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.google',
                    }),
                  },
                  {
                    value: 'awss3',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.awss3',
                    }),
                  },
                  {
                    value: 'r2',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.r2',
                    }),
                  },
                  {
                    value: 'ftp',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.ftp',
                    }),
                  },
                  {
                    value: 'ssh',
                    label: intl.formatMessage({
                      id: 'plugin.htmlcache.storage-type.ssh',
                    }),
                  },
                ]}
              />
              <ProFormText
                name="storage_url"
                label={intl.formatMessage({ id: 'plugin.storage.url' })}
                placeholder=""
              />
              <div className={storageType === 'local' ? 'hidden' : ''}>
                <ProFormRadio.Group
                  name="keep_local"
                  label={intl.formatMessage({
                    id: 'plugin.storage.keep-local',
                  })}
                  options={[
                    {
                      value: false,
                      label: intl.formatMessage({
                        id: 'plugin.storage.keep-local.no',
                      }),
                    },
                    {
                      value: true,
                      label: intl.formatMessage({
                        id: 'plugin.storage.keep-local.yes',
                      }),
                    },
                  ]}
                  extra={intl.formatMessage({
                    id: 'plugin.storage.keep-local.description',
                  })}
                />
              </div>
              <StorageCredentialsFields
                storageType={storageType}
                showDivider
                sshPrivateKeySlot={
                  <>
                    <Upload
                      name="file"
                      className="logo-uploader"
                      showUploadList={false}
                      accept=".crt,.pem,.key"
                      customRequest={async (e) =>
                        handleUploadFile('ssh_private_key', e)
                      }
                    >
                      <Button type="primary">
                        <FormattedMessage id="plugin.htmlcache.ssh.or-key.upload" />
                      </Button>
                    </Upload>
                    {pushSetting.ssh_private_key && (
                      <div className="upload-file">
                        {pushSetting.ssh_private_key}
                      </div>
                    )}
                  </>
                }
              />
            </ProForm>
          )}
        </div>
      </Card>
      <VipModal />
    </NewContainer>
  );
};

export default PluginStorage;
