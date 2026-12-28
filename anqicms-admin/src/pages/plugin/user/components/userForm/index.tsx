import ArchivePicker from '@/components/archiveSearch/ArchivePicker';
import AttachmentSelect from '@/components/attachment';
import CustomFieldTextsEditor from '@/components/customFieldTexts';
import {
  getArchives,
  getCategories,
  pluginGetUserFieldsSetting,
  pluginGetUserGroups,
  pluginGetUserInfo,
  pluginSaveUserInfo,
} from '@/services';
import {
  DeleteOutlined,
  LeftOutlined,
  PlusOutlined,
  RightOutlined,
} from '@ant-design/icons';
import {
  ModalForm,
  ProForm,
  ProFormCheckbox,
  ProFormDatePicker,
  ProFormDigit,
  ProFormInstance,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { Button, Divider, Image, Tag, message } from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';

export type UserFormProps = {
  onCancel: (flag?: boolean) => void;
  onSubmit: (flag?: boolean) => Promise<void>;
  open: boolean;
  user: any;
};

const UserForm: React.FC<UserFormProps> = (props) => {
  const formRef = useRef<ProFormInstance>();
  const [userFields, setUserFields] = useState<any[]>([]);
  const [user, setUser] = useState<any>({ extra: {} });
  const [categories, setCategories] = useState<any[]>([]);
  const [fetched, setFetched] = useState<boolean>(false);
  const intl = useIntl();
  const [searchArchives, setSearchArchives] = useState<any[]>([
    {
      id: 0,
      title: intl.formatMessage({
        id: 'content.parent_id.empty',
      }),
    },
  ]);
  const [selectedArchives, setSelectedArchives] = useState<any[]>([]);

  const getSelectedArchives = (arcIds: number[]) => {
    if (arcIds.length > 0) {
      // 存在了再处理
      getArchives({
        id: arcIds.join(','),
        limit: 20,
      }).then((res) => {
        if (res.data) {
          setSelectedArchives(res.data);
          setSearchArchives(res.data);
        }
      });
    }
  };

  const initData = async () => {
    let res: any = { data: {} };
    try {
      res = await pluginGetUserFieldsSetting();
    } catch (e) {
      // 字段配置失败不应让弹窗永远不出现，继续用空字段渲染。
    }
    let fields = res.data?.fields || [];
    setUserFields(fields);
    pluginGetUserInfo({ id: props.user.id })
      .then((res) => {
        let data = res.data || { extra: {}, status: 1 };
        if (typeof data.extra === 'undefined' || data.extra === null) {
          data.extra = {};
        }
        // 0=未设置，必须转成 undefined：DatePicker 会把数字 0 解析成 dayjs(0)，
        // 直接显示成 1970-01-01，看起来像是用户组已设了过期时间。
        if (data.expire_time > 0) {
          data.expire_time = dayjs(data.expire_time * 1000);
        } else {
          data.expire_time = undefined;
        }
        if (data.birthday > 0) {
          data.birthday = dayjs(data.birthday * 1000);
        } else {
          data.birthday = undefined;
        }
        // 老数据/未设置区号时与前端口径一致，默认展示 86，避免输入框为空看不出当前区号。
        if (!data.phone_country) {
          data.phone_country = '86';
        }
        if (data.avatar_url) {
          data.avatar_url = data.full_avatar_url;
        }
        let arcIds = [];
        // eslint-disable-next-line guard-for-in
        for (let i in fields) {
          let field = fields[i];
          if (
            field.type === 'archive' &&
            data.extra?.[field.field_name]?.value?.length > 0
          ) {
            arcIds.push(...data.extra[field.field_name].value);
          }
        }
        getSelectedArchives(arcIds);
        getCategories({ type: 1 }).then((res) => {
          setCategories(res.data || []);
        });
        setUser(data);
        setFetched(true);
      })
      .catch(() => {
        // 详情请求失败时也把弹窗放出来，避免点了「修改」毫无反应。
        message.error(
          intl.formatMessage({ id: 'plugin.user.detail.load-failed' }),
        );
        setFetched(true);
      });
  };

  useEffect(() => {
    initData();
  }, []);

  // 日期字段统一归一为 Unix 秒（0=清空）：清空后表单值可能是 undefined/NaN，
  // 而 user state 里仍留着初始化时的 dayjs 对象——直接并入请求体会被
  // JSON.stringify 序列化成 ISO 字符串，后端按 int64 解析直接报错。
  // ProFormDatePicker 的 transform 已经把日期转成 Unix 秒，这里对数字必须原样保留：
  // 若再 dayjs(秒数) 一次会被当成毫秒，2027-xx-xx 变成 1970-01-21，
  // 反复保存后一路收敛到 1970-01-01。
  const toUnixSeconds = (value: any): number => {
    if (value === null || value === undefined || value === '') {
      return 0;
    }
    if (typeof value === 'number') {
      return Number.isFinite(value) ? Math.trunc(value) : 0;
    }
    if (dayjs.isDayjs(value)) {
      return value.isValid() ? value.unix() : 0;
    }
    const parsed = dayjs(value);
    return parsed.isValid() ? parsed.unix() : 0;
  };

  const onSubmit = async (values: any) => {
    const data = Object.assign({}, user, values);
    data.expire_time = toUnixSeconds(values.expire_time);
    data.birthday = toUnixSeconds(values.birthday);
    // 积分只读展示，编辑保存不提交 integral，避免误覆盖后端积分记账（后端也会忽略该字段）。
    delete data.integral;

    const res = await pluginSaveUserInfo(data);
    message.info(res.msg);

    props.onSubmit();
  };

  const handleCleanExtraField = (field: string) => {
    const extra: any = {};
    extra[field] = { value: '' };

    formRef?.current?.setFieldsValue({ extra });

    delete user.extra[field];
    setUser((prevUser: any) => ({
      ...prevUser,
      extra: {
        ...user.extra,
      },
    }));
  };

  const handleUploadExtraField = (field: string, row: any) => {
    const extra: any = {};
    extra[field] = { value: row.file_path };
    formRef?.current?.setFieldsValue({ extra });
    if (!user.extra) {
      user.extra = {};
    }
    if (!user.extra[field]) {
      user.extra[field] = {};
    }
    user.extra[field].value = row.file_path;

    setUser((prevUser: any) => ({
      ...prevUser,
      extra: {
        ...user.extra,
      },
    }));
  };

  const handleMoveExtraFieldItem = (
    field: string,
    index: number,
    direction: 'up' | 'down',
  ) => {
    if (direction === 'up') {
      if (index <= 0) {
        return;
      }
      const temp = user.extra[field].value[index];
      user.extra[field].value[index] = user.extra[field].value[index - 1];
      user.extra[field].value[index - 1] = temp;
    } else {
      if (index >= user.extra[field].value.length - 1) {
        return;
      }
      const temp = user.extra[field].value[index];
      user.extra[field].value[index] = user.extra[field].value[index + 1];
      user.extra[field].value[index + 1] = temp;
    }

    setUser((prevUser: any) => ({
      ...prevUser,
      extra: {
        ...user.extra,
      },
    }));
  };

  const handleCleanExtraFieldItem = (field: string, index: number) => {
    user.extra[field]?.value?.splice(index, 1);
    const extra: any = {};
    extra[field] = { value: user.extra[field]?.value };
    formRef?.current?.setFieldsValue({ extra });

    setUser((prevUser: any) => ({
      ...prevUser,
      extra: {
        ...prevUser.extra,
        [field]: user.extra[field],
      },
    }));
  };

  const handleUploadExtraFieldItem = (field: string, rows: any) => {
    if (!user.extra[field]) {
      user.extra[field] = { value: [] };
    }
    if (!user.extra[field].value?.length) {
      user.extra[field].value = [];
    }
    for (const row of rows) {
      let exists = false;
      for (const i in user.extra[field].value) {
        if (user.extra[field].value[i] === row.file_path) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        user.extra[field].value.push(row.file_path);
      }
    }
    const extra: any = {};
    extra[field] = { value: user.extra[field].value };
    formRef?.current?.setFieldsValue({ extra });

    setUser((prevUser: any) => ({
      ...prevUser,
      extra: {
        ...prevUser.extra,
        [field]: user.extra[field],
      },
    }));
  };

  // texts 字段的统一入口：子组件回传序列化后的条目数组，state 与表单同步更新
  const onChangeExtraTexts = (field: string, list: any[]) => {
    const nextExtra = {
      ...(user.extra || {}),
      [field]: { ...(user.extra?.[field] || {}), value: list },
    };
    setUser((prev: any) => ({ ...prev, extra: nextExtra }));
    const extra: any = {};
    extra[field] = { value: list };
    formRef?.current?.setFieldsValue({ extra });
  };

  const onSearchArchives = (e: any) => {
    getArchives({ title: e, pageSize: 10 }).then((res) => {
      // 如果是已经有选择的 ParentId,则把它加入到开头
      const searchItems: any[] = [];
      if (selectedArchives) {
        searchItems.push(...selectedArchives);
      } else {
        searchItems.push({
          id: 0,
          title: intl.formatMessage({
            id: 'content.parent_id.empty',
          }),
        });
      }
      setSearchArchives(searchItems.concat(res.data || []));
    });
  };

  const handleDeleteAvatarUrl = () => {
    user.avatar_url = '';
    setUser((prevUser: any) => ({
      ...prevUser,
      avatar_url: '',
    }));
  };

  const handleUploadAvatarUrl = (row: any) => {
    user.avatar_url = row.file_path;
    setUser((prevUser: any) => ({
      ...prevUser,
      avatar_url: row.file_path,
    }));
  };

  const renderVerifyStatus = (value: any, verified: boolean) => {
    if (!value) {
      return (
        <span style={{ color: 'rgba(0, 0, 0, 0.45)' }}>
          {intl.formatMessage({ id: 'plugin.user.not-bound' })}
        </span>
      );
    }
    return verified ? (
      <Tag color="green">
        {intl.formatMessage({ id: 'plugin.user.verified' })}
      </Tag>
    ) : (
      <Tag color="orange">
        {intl.formatMessage({ id: 'plugin.user.unverified' })}
      </Tag>
    );
  };

  return fetched ? (
    <ModalForm
      width={600}
      title={
        props.user?.id
          ? intl.formatMessage({ id: 'plugin.user.edit' })
          : intl.formatMessage({ id: 'plugin.user.add' })
      }
      open={props.open}
      layout="horizontal"
      onOpenChange={(flag) => {
        if (!flag) {
          props.onCancel(flag);
        }
      }}
      formRef={formRef}
      initialValues={user}
      onFinish={async (values) => {
        onSubmit(values);
      }}
    >
      <ProFormText label={intl.formatMessage({ id: 'plugin.user.avatar_url' })}>
        {user.avatar_url ? (
          <div className="ant-upload-item">
            <Image
              preview={{
                src: user.avatar_url,
              }}
              src={user.avatar_url}
            />
            <span className="delete" onClick={() => handleDeleteAvatarUrl()}>
              <DeleteOutlined />
            </span>
          </div>
        ) : (
          <AttachmentSelect
            onSelect={(row) => handleUploadAvatarUrl(row)}
            open={false}
          >
            <div className="ant-upload-item">
              <div className="add">
                <PlusOutlined />
                <div style={{ marginTop: 8 }}>
                  <FormattedMessage id="plugin.pay.upload" />
                </div>
              </div>
            </div>
          </AttachmentSelect>
        )}
      </ProFormText>
      <ProFormText
        name="user_name"
        label={intl.formatMessage({ id: 'plugin.user.user-name' })}
      />
      <ProFormText
        label={intl.formatMessage({ id: 'plugin.user.integral-current' })}
        extra={intl.formatMessage({ id: 'plugin.user.integral-readonly-tip' })}
      >
        {/* 积分是整数原值（不做除 100 换算），只读展示；修改需走「调整积分」。 */}
        <span>{user.integral ?? 0}</span>
      </ProFormText>
      <ProFormText
        label={intl.formatMessage({ id: 'plugin.user.integral-frozen' })}
      >
        {/* 冻结积分与可用积分同样是整数原值，只读展示。 */}
        <span>{user.frozen_integral ?? 0}</span>
      </ProFormText>
      <ProFormText
        label={intl.formatMessage({ id: 'plugin.user.integral-available' })}
      >
        <span>{(user.integral ?? 0) - (user.frozen_integral ?? 0)}</span>
      </ProFormText>
      <ProFormText
        name="first_name"
        label={intl.formatMessage({ id: 'plugin.user.first-name' })}
      />
      <ProFormText
        name="last_name"
        label={intl.formatMessage({ id: 'plugin.user.last-name' })}
      />
      <ProFormDatePicker
        name="birthday"
        label={intl.formatMessage({ id: 'plugin.user.birthday' })}
        width="lg"
        transform={(value, namePath) => {
          return { [namePath]: value ? dayjs(value).unix() : 0 };
        }}
      />
      <ProFormText
        name="real_name"
        label={intl.formatMessage({ id: 'plugin.user.real-name' })}
      />
      <ProFormText
        name="phone_country"
        label={intl.formatMessage({ id: 'plugin.user.phone-country' })}
        extra={intl.formatMessage({ id: 'plugin.user.phone-country.description' })}
        placeholder="86"
      />
      <ProFormText
        name="phone"
        label={intl.formatMessage({ id: 'plugin.user.phone' })}
        extra={
          <>
            {intl.formatMessage({ id: 'plugin.user.verify-status' })}: 
            {renderVerifyStatus(user.phone, user.phone_verified)}
          </>
        }
      />
      <ProFormText
        name="email"
        label={intl.formatMessage({ id: 'plugin.user.email' })}
        extra={
          <>
            {intl.formatMessage({ id: 'plugin.user.verify-status' })}: 
            {renderVerifyStatus(user.email, user.email_verified)}
          </>
        }
      />
      <ProFormText
        name="password"
        label={intl.formatMessage({ id: 'plugin.user.password' })}
        extra={intl.formatMessage({ id: 'plugin.user.password.description' })}
      />
      <ProFormTextArea
        name="introduce"
        label={intl.formatMessage({ id: 'plugin.user.introduce' })}
      />
      <ProFormText
        name="job_title"
        label={intl.formatMessage({ id: 'plugin.user.job-title' })}
        extra={intl.formatMessage({ id: 'plugin.user.job-title.description' })}
      />
      <ProFormTextArea
        name="credentials"
        label={intl.formatMessage({ id: 'plugin.user.credentials' })}
        extra={intl.formatMessage({ id: 'plugin.user.credentials.description' })}
        fieldProps={{ rows: 3 }}
      />
      <ProFormTextArea
        name="social_profiles"
        label={intl.formatMessage({ id: 'plugin.user.social-profiles' })}
        extra={intl.formatMessage({
          id: 'plugin.user.social-profiles.description',
        })}
        fieldProps={{ rows: 3 }}
      />
      <ProFormTextArea
        name="remark"
        label={intl.formatMessage({ id: 'plugin.user.remark' })}
        extra={intl.formatMessage({ id: 'plugin.user.remark.description' })}
        fieldProps={{ rows: 2 }}
      />
      <ProFormRadio.Group
        name="is_retailer"
        label={intl.formatMessage({ id: 'plugin.user.is-retailer' })}
        options={[
          {
            label: intl.formatMessage({ id: 'plugin.user.is-retailer.no' }),
            value: 0,
          },
          {
            label: intl.formatMessage({ id: 'plugin.user.is-retailer.yes' }),
            value: 1,
          },
        ]}
      />
      <ProFormText
        name="invite_code"
        label={intl.formatMessage({ id: 'plugin.user.invite-code' })}
        extra={intl.formatMessage({
          id: 'plugin.user.invite-code.description',
        })}
      />
      <ProFormDigit
        name="parent_id"
        label={intl.formatMessage({ id: 'plugin.user.parent.user-id' })}
      />
      <ProFormSelect
        label={intl.formatMessage({ id: 'plugin.user.group' })}
        name="group_id"
        request={async () => {
          const res = await pluginGetUserGroups();
          return res.data || [];
        }}
        fieldProps={{
          fieldNames: {
            label: 'title',
            value: 'id',
          },
        }}
      />
      <ProFormDatePicker
        name="expire_time"
        label={intl.formatMessage({ id: 'plugin.user.expire' })}
        extra={intl.formatMessage({ id: 'plugin.user.expire.description' })}
        width="lg"
        transform={(value, namePath) => {
          return { [namePath]: value ? dayjs(value).unix() : 0 };
        }}
      />
      <ProFormRadio.Group
        label={intl.formatMessage({ id: 'website.status' })}
        name="status"
        options={[
          {
            label: intl.formatMessage({ id: 'plugin.user.normal' }),
            value: 1,
          },
          {
            label: intl.formatMessage({ id: 'plugin.user.pending' }),
            value: 0,
          },
          {
            label: intl.formatMessage({ id: 'plugin.user.blocked' }),
            value: -1,
          },
        ]}
      />
      <Divider>
        <FormattedMessage id="plugin.user.extra-fields" />
      </Divider>
      {userFields.map((item: any) =>
        item.type === 'text' ? (
          <ProFormText
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            required={item.required ? true : false}
            placeholder={
              item.content &&
              intl.formatMessage({ id: 'plugin.user.extra-fields.default' }) +
                item.content
            }
          />
        ) : item.type === 'number' ? (
          <ProFormDigit
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            required={item.required ? true : false}
            placeholder={
              item.content &&
              intl.formatMessage({ id: 'plugin.user.extra-fields.default' }) +
                item.content
            }
          />
        ) : item.type === 'textarea' ? (
          <ProFormTextArea
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            required={item.required ? true : false}
            placeholder={
              item.content &&
              intl.formatMessage({ id: 'plugin.user.extra-fields.default' }) +
                item.content
            }
          />
        ) : item.type === 'editor' ? (
          <ProFormTextArea
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            required={item.required ? true : false}
            placeholder={
              item.content &&
              intl.formatMessage({ id: 'plugin.user.extra-fields.default' }) +
                item.content
            }
          />
        ) : item.type === 'radio' ? (
          <ProFormRadio.Group
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            request={async () => {
              const tmpData = item.content.split('\n');
              const data = [];
              for (const item1 of tmpData) {
                data.push({ label: item1, value: item1 });
              }
              return data;
            }}
          />
        ) : item.type === 'checkbox' ? (
          <ProFormCheckbox.Group
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            request={async () => {
              const tmpData = item.content.split('\n');
              const data = [];
              for (const item1 of tmpData) {
                data.push({ label: item1, value: item1 });
              }
              return data;
            }}
          />
        ) : item.type === 'select' ? (
          <ProFormSelect
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
            request={async () => {
              const tmpData = item.content.split('\n');
              const data = [];
              for (const item1 of tmpData) {
                data.push({ label: item1, value: item1 });
              }
              return data;
            }}
          />
        ) : item.type === 'image' ? (
          <ProFormText
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
          >
            {user.extra?.[item.field_name]?.value ? (
              <div className="ant-upload-item">
                <Image
                  preview={{
                    src: user.extra[item.field_name]?.value,
                  }}
                  src={user.extra[item.field_name]?.value}
                />
                <span
                  className="delete"
                  onClick={() => handleCleanExtraField(item.field_name)}
                >
                  <DeleteOutlined />
                </span>
              </div>
            ) : (
              <AttachmentSelect
                onSelect={(row) => handleUploadExtraField(item.field_name, row)}
                open={false}
              >
                <div className="ant-upload-item">
                  <div className="add">
                    <PlusOutlined />
                    <div style={{ marginTop: 8 }}>
                      <FormattedMessage id="plugin.pay.upload" />
                    </div>
                  </div>
                </div>
              </AttachmentSelect>
            )}
          </ProFormText>
        ) : item.type === 'images' ? (
          <ProFormText
            name={['extra', item.field_name, 'value']}
            label={item.name}
          >
            {user.extra?.[item.field_name]?.value?.length
              ? user.extra[item.field_name].value.map(
                  (inner: string, idx: number) => (
                    <div className="ant-upload-item" key={idx}>
                      <Image
                        preview={{
                          src: inner,
                        }}
                        src={inner}
                      />
                      <div className="ant-upload-item-action">
                        <Tag
                          onClick={() =>
                            handleMoveExtraFieldItem(item.field_name, idx, 'up')
                          }
                        >
                          <LeftOutlined />
                        </Tag>
                        <Tag
                          color="red"
                          onClick={() =>
                            handleCleanExtraFieldItem(item.field_name, idx)
                          }
                        >
                          <DeleteOutlined />
                        </Tag>
                        <Tag
                          onClick={() =>
                            handleMoveExtraFieldItem(
                              item.field_name,
                              idx,
                              'down',
                            )
                          }
                        >
                          <RightOutlined />
                        </Tag>
                      </div>
                    </div>
                  ),
                )
              : null}
            <AttachmentSelect
              onSelect={(rows) =>
                handleUploadExtraFieldItem(item.field_name, rows)
              }
              open={false}
              multiple={true}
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
        ) : item.type === 'file' ? (
          <ProFormText
            key={item.field_name}
            name={['extra', item.field_name, 'value']}
            label={item.name}
          >
            {user.extra?.[item.field_name]?.value ? (
              <div className="ant-upload-item ant-upload-file">
                <div style={{ height: 60 }}>
                  <a
                    href={user.extra[item.field_name]?.value}
                    target="_blank"
                    rel="noreferrer"
                  >
                    {user.extra[item.field_name]?.value}
                  </a>
                </div>
                <span
                  className="delete"
                  onClick={() => handleCleanExtraField(item.field_name)}
                >
                  <DeleteOutlined />
                </span>
              </div>
            ) : (
              <AttachmentSelect
                onSelect={(row) => handleUploadExtraField(item.field_name, row)}
                open={false}
              >
                <Button>
                  <FormattedMessage id="plugin.pay.upload" />
                </Button>
              </AttachmentSelect>
            )}
          </ProFormText>
        ) : item.type === 'texts' ? (
          <CustomFieldTextsEditor
            field={item}
            value={user.extra?.[item.field_name]?.value || []}
            onChange={(list: any[]) =>
              onChangeExtraTexts(item.field_name, list)
            }
          />
        ) : item.type === 'archive' ? (
          <ProForm.Item
            label={item.name}
            name={['extra', item.field_name, 'value']}
          >
            <ArchivePicker />
          </ProForm.Item>
        ) : item.type === 'category' ? (
          <ProFormText label={item.name}>
            <ProFormSelect
              showSearch
              name={['extra', item.field_name, 'value']}
              mode={'single'}
              options={[
                {
                  title: intl.formatMessage({
                    id: 'content.please-select',
                  }),
                  value: 0,
                  status: 1,
                },
              ]
                .concat(categories)
                .map((cat: any) => ({
                  title: cat.title,
                  label: (
                    <div title={cat.title}>
                      {cat.parents?.length > 0 ? (
                        <span className="text-muted">
                          {cat.parents
                            ?.map((parent: any) => parent.title)
                            .join(' > ')}
                          {' > '}
                        </span>
                      ) : (
                        ''
                      )}
                      {cat.title}
                    </div>
                  ),
                  value: cat.id,
                  disabled: cat.status !== 1,
                }))}
              fieldProps={{
                showSearch: true,
                filterOption: (input: string, option: any) =>
                  (option?.title ?? option?.label)
                    .toLowerCase()
                    .includes(input.toLowerCase()),
              }}
            />
          </ProFormText>
        ) : (
          ''
        ),
      )}
    </ModalForm>
  ) : null;
};

export default UserForm;
