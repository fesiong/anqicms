import { FormattedMessage, useIntl } from '@umijs/max';
import { Divider, Form, Input, InputNumber, Radio } from 'antd';
import React from 'react';

/**
 * 共享的「对象存储 / 传输凭据」表单。
 *
 * 为什么抽成共享组件：仓库里有三处需要填同一套厂商凭据——
 *   1. 资源存储（anqicms-admin/src/pages/plugin/storage）
 *   2. 静态缓存（anqicms-admin/src/pages/plugin/htmlcache）
 *   3. 备份专用远端存储（anqicms-admin/src/pages/plugin/backup）
 *
 * 之前是三份各 200~300 行的表单代码，改一个厂商要同步改三处，
 * 漏改就会「某一页没有这个字段、另一页多一个字段」，且没有任何提示。
 * 后端那边已经把凭据收敛成一份公共结构体（config.PluginStorageCredentials），
 * 前端这里对应收敛成一份组件。
 *
 * ⚠️ 用的是 antd 原生 Form.Item / Input，不是 ProFormText：
 * ProForm 内部渲染的就是 antd Form，两者在同一 Form 上下文里的排版完全一致，
 * 但 antd 原生组件放进普通 antd Form（备份页）也能正常工作——
 * 共享组件必须同时服务 ProForm 与 antd Form 两种宿主。
 *
 * ⚠️ 字段名必须与后端 config.PluginStorageCredentials 的 json tag 逐字一致，
 * 否则保存时后端会当成「未传字段」而静默丢弃。
 */
export type StorageCredentialsFieldsProps = {
  /** 当前存储类型：local | aliyun | tencent | qiniu | upyun | google | awss3 | r2 | ftp | ssh */
  storageType?: string;
  /** 是否显示厂商分组标题（Divider） */
  showDivider?: boolean;
  /**
   * SSH 私钥自定义区域（上传按钮等）。
   * 传入后不再渲染 ssh_private_key 输入框——上传接口本身会把私钥文件名落库，
   * 表单里再放一个同名输入框会在提交时用旧文件名覆盖刚上传的那一份。
   */
  sshPrivateKeySlot?: React.ReactNode;
};

const QINIU_REGION_OPTIONS = [
  { value: 'z0', labelKey: 'plugin.htmlcache.qiniu.region.z0' },
  { value: 'z1', labelKey: 'plugin.htmlcache.qiniu.region.z1' },
  { value: 'z2', labelKey: 'plugin.htmlcache.qiniu.region.z2' },
  { value: 'na0', labelKey: 'plugin.htmlcache.qiniu.region.na0' },
  { value: 'as0', labelKey: 'plugin.htmlcache.qiniu.region.as0' },
  { value: 'cn-east-2', labelKey: 'plugin.htmlcache.qiniu.region.cn-east2' },
  { value: 'fog-cn-east-1', labelKey: 'plugin.htmlcache.qiniu.region.fog-cn-east1' },
];

const StorageCredentialsFields: React.FC<StorageCredentialsFieldsProps> = ({
  storageType,
  showDivider = true,
  sshPrivateKeySlot,
}) => {
  const intl = useIntl();
  const t = (id: string) => intl.formatMessage({ id });

  // 每个厂商一个块：只有当前选中的类型才显示，其余隐藏但仍随表单提交。
  // （保持与改造前一致：切换存储类型不会清空另一个厂商已填的值。）
  const block = (
    active: boolean,
    titleKey: string,
    children: React.ReactNode,
  ) => (
    <div style={{ display: active ? undefined : 'none' }}>
      {showDivider && (
        <Divider>
          <FormattedMessage id={titleKey} />
        </Divider>
      )}
      {children}
    </div>
  );

  return (
    <>
      {block(storageType === 'aliyun', 'plugin.htmlcache.storage-type.aliyun', (
        <>
          <Form.Item
            name="aliyun_endpoint"
            label={t('plugin.htmlcache.aliyun.endpoint')}
          >
            <Input
              placeholder={t('plugin.htmlcache.aliyun.endpoint.placeholder')}
            />
          </Form.Item>
          <Form.Item name="aliyun_access_key_id" label="AccessKeyId">
            <Input />
          </Form.Item>
          <Form.Item name="aliyun_access_key_secret" label="AccessKeySecret">
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="aliyun_bucket_name"
            label={t('plugin.htmlcache.aliyun.bucket-name')}
          >
            <Input />
          </Form.Item>
        </>
      ))}

      {block(storageType === 'tencent', 'plugin.htmlcache.storage-type.tencent', (
        <>
          <Form.Item name="tencent_secret_id" label="SecretId">
            <Input />
          </Form.Item>
          <Form.Item name="tencent_secret_key" label="SecretKey">
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="tencent_bucket_url"
            label={t('plugin.htmlcache.tencent.bucket-url')}
          >
            <Input
              placeholder={t('plugin.htmlcache.tencent.bucket-url.placeholder')}
            />
          </Form.Item>
        </>
      ))}

      {block(storageType === 'qiniu', 'plugin.htmlcache.storage-type.qiniu', (
        <>
          <Form.Item name="qiniu_access_key" label="AccessKey">
            <Input />
          </Form.Item>
          <Form.Item name="qiniu_secret_key" label="SecretKey">
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="qiniu_bucket"
            label={t('plugin.htmlcache.qiniu.bucket-name')}
          >
            <Input
              placeholder={t('plugin.htmlcache.qiniu.bucket-name.placeholder')}
            />
          </Form.Item>
          <Form.Item
            name="qiniu_region"
            label={t('plugin.htmlcache.qiniu.region')}
          >
            <Radio.Group>
              {QINIU_REGION_OPTIONS.map((opt) => (
                <Radio key={opt.value} value={opt.value}>
                  {t(opt.labelKey)}
                </Radio>
              ))}
            </Radio.Group>
          </Form.Item>
        </>
      ))}

      {block(storageType === 'upyun', 'plugin.htmlcache.storage-type.upyun', (
        <>
          <Form.Item
            name="upyun_bucket"
            label={t('plugin.htmlcache.upyun.bucket')}
          >
            <Input />
          </Form.Item>
          <Form.Item
            name="upyun_operator"
            label={t('plugin.htmlcache.upyun.operator')}
          >
            <Input />
          </Form.Item>
          <Form.Item
            name="upyun_password"
            label={t('plugin.htmlcache.upyun.password')}
          >
            <Input.Password />
          </Form.Item>
        </>
      ))}

      {block(storageType === 'google', 'plugin.htmlcache.storage-type.google', (
        <>
          <Form.Item
            name="google_project_id"
            label={t('plugin.htmlcache.google.project_id')}
          >
            <Input
              placeholder={t('plugin.htmlcache.google.project_id.placeholder')}
            />
          </Form.Item>
          <Form.Item
            name="google_bucket_name"
            label={t('plugin.htmlcache.google.bucket_name')}
          >
            <Input />
          </Form.Item>
          <Form.Item
            name="google_credentials_json"
            label={t('plugin.htmlcache.google.credentials_json')}
          >
            <Input.TextArea
              rows={3}
              placeholder={t('plugin.htmlcache.google.credentials_json.placeholder')}
            />
          </Form.Item>
        </>
      ))}

      {block(
        storageType === 'awss3' || storageType === 'r2',
        storageType === 'r2'
          ? 'plugin.htmlcache.storage-type.r2'
          : 'plugin.htmlcache.storage-type.awss3',
        (
          <>
            <Form.Item
              name="s3_region"
              label={t('plugin.htmlcache.awss3.s3_region')}
            >
              <Input
                placeholder={t('plugin.htmlcache.awss3.s3_region.placeholder')}
              />
            </Form.Item>
            <Form.Item name="s3_endpoint" label="Endpoint">
              <Input placeholder="https://<account>.r2.cloudflarestorage.com" />
            </Form.Item>
            <Form.Item name="s3_access_key" label="AccessKey">
              <Input />
            </Form.Item>
            <Form.Item name="s3_secret_key" label="SecretKey">
              <Input.Password />
            </Form.Item>
            <Form.Item
              name="s3_bucket"
              label={t('plugin.htmlcache.awss3.s3_bucket')}
            >
              <Input />
            </Form.Item>
          </>
        ),
      )}

      {block(storageType === 'ftp', 'plugin.htmlcache.storage-type.ftp', (
        <>
          <p>{t('plugin.htmlcache.ftp.tips')}</p>
          <Form.Item name="ftp_host" label={t('plugin.htmlcache.ftp.host')}>
            <Input />
          </Form.Item>
          <Form.Item name="ftp_port" label={t('plugin.htmlcache.ftp.port')}>
            <InputNumber min={0} max={65535} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item
            name="ftp_username"
            label={t('plugin.htmlcache.ftp.username')}
          >
            <Input />
          </Form.Item>
          <Form.Item
            name="ftp_password"
            label={t('plugin.htmlcache.ftp.password')}
          >
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="ftp_webroot"
            label={t('plugin.htmlcache.ftp.webroot')}
          >
            <Input />
          </Form.Item>
        </>
      ))}

      {block(storageType === 'ssh', 'plugin.htmlcache.storage-type.ssh', (
        <>
          <Form.Item name="ssh_host" label={t('plugin.htmlcache.ssh.host')}>
            <Input />
          </Form.Item>
          <Form.Item name="ssh_port" label={t('plugin.htmlcache.ssh.port')}>
            <InputNumber min={0} max={65535} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item
            name="ssh_username"
            label={t('plugin.htmlcache.ssh.username')}
          >
            <Input />
          </Form.Item>
          <Form.Item
            name="ssh_password"
            label={t('plugin.htmlcache.ssh.password')}
          >
            <Input.Password />
          </Form.Item>
          {sshPrivateKeySlot ? (
            <Form.Item
              label={t('plugin.htmlcache.ssh.or-key')}
              extra={t('plugin.htmlcache.ssh.or-key.description')}
            >
              {sshPrivateKeySlot}
            </Form.Item>
          ) : (
            <Form.Item
              name="ssh_private_key"
              label={t('plugin.htmlcache.ssh.or-key')}
              extra={t('plugin.htmlcache.ssh.or-key.description')}
            >
              <Input placeholder="ssh_private_key.key" />
            </Form.Item>
          )}
          <Form.Item
            name="ssh_webroot"
            label={t('plugin.htmlcache.ssh.webroot')}
          >
            <Input />
          </Form.Item>
        </>
      ))}
    </>
  );
};

export default StorageCredentialsFields;
