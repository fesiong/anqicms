import { getPlaceSetting, savePlaceSetting } from '@/services/place';
import {
  ActionType,
  ModalForm,
  ProColumns,
  ProFormDigit,
  ProFormInstance,
  ProFormRadio,
  ProFormSwitch,
  ProFormText,
  ProFormTextArea,
  ProTable,
} from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { Button, Modal, Space, message } from 'antd';
import React, { useEffect, useRef, useState } from 'react';
import { mergePlaceSettingPayload } from '../../utils';

export type PlaceSettingProps = {
  onCancel: (flag?: boolean) => void;
  onSubmit: (flag?: boolean) => Promise<void>;
  open: boolean;
};

let submitting = false;

const PlaceSetting: React.FC<PlaceSettingProps> = (props) => {
  const formRef = useRef<ProFormInstance>();
  const actionRef = useRef<ActionType>();
  const [editVisible, setEditVisible] = useState<boolean>(false);
  const [currentField, setCurrentField] = useState<any>({});
  const [setting, setSetting] = useState<any>({ fields: [] });
  const [fetched, setFetched] = useState<boolean>(false);
  const intl = useIntl();

  const getSetting = async () => {
    const res = await getPlaceSetting({});
    let setting = {
      fields: [],
      subsite_json_ld: true,
      virtual_long_tail: false,
      batch_max_sites: 500,
      ...(res.data || {}),
    };

    // fields 由自定义字段表格维护，不能写入表单 store：否则全量读取表单值时
    // 会带回旧快照，保存时把新增/删除后的字段覆盖掉。
    const { fields: _fields, ...formFields } = setting;
    formRef.current?.setFieldsValue(formFields);
    setSetting(setting);
    setFetched(true);
  };

  useEffect(() => {
    getSetting();
  }, []);

  const handleRemoveItem = (record: any, index: number) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'content.module.field.delete.confirm' }),
      content: intl.formatMessage({
        id: 'content.module.field.delete.content',
      }),
      onOk: async () => {
        setting.fields.splice(index, 1);
        setting.fields = [].concat(setting.fields);
        setSetting(setting);
        if (actionRef.current) {
          actionRef.current.reload();
        }
      },
    });
  };

  const handleSaveField = async (values: any) => {
    if (!setting.fields) {
      setting.fields = [];
    }
    let reg = /^[a-z][0-9a-z_]+$/;
    if (!values.field_name || !reg.test(values.field_name)) {
      message.error(intl.formatMessage({ id: 'content.module.field.error' }));
      return;
    }
    let exists = false;
    for (let i in setting.fields) {
      if (setting.fields[i].field_name === values.field_name) {
        exists = true;
        setting.fields[i] = Object.assign(setting.fields[i], values);
      }
    }
    if (!exists) {
      setting.fields.push(values);
    }
    setting.fields = [].concat(setting.fields);
    setSetting(setting);
    if (actionRef.current) {
      actionRef.current.reload();
    }
    setEditVisible(false);
  };

  const handleSaveSetting = async (values: any) => {
    if (submitting) {
      return;
    }
    submitting = true;
    let hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );

    const formValues = formRef.current?.getFieldsValue(true) || {};
    let postData = mergePlaceSettingPayload(setting, formValues, values);

    savePlaceSetting(postData)
      .then((res) => {
        if (res.code === 0) {
          message.success(res.msg);
          setEditVisible(false);
          if (actionRef.current) {
            actionRef.current.reload();
          }
          props.onSubmit();
        } else {
          message.error(res.msg);
        }
      })
      .finally(() => {
        submitting = false;
        hide();
      });
  };

  const handleChangeOpen = (e: any) => {
    setSetting({
      ...setting,
      open: e.target.value,
    });
  };

  const columns: ProColumns<any>[] = [
    {
      title: intl.formatMessage({ id: 'content.module.field.name' }),
      dataIndex: 'name',
    },
    {
      title: intl.formatMessage({ id: 'content.module.field.field-name' }),
      dataIndex: 'field_name',
    },
    {
      title: intl.formatMessage({ id: 'content.module.field.type' }),
      dataIndex: 'type',
      render: (text: any, record) => (
        <div>
          <span>
            {record.is_system
              ? intl.formatMessage({ id: 'content.module.field.type.built-in' })
              : ''}
          </span>
          <span>{text}</span>
        </div>
      ),
    },
    {
      title: intl.formatMessage({ id: 'content.module.field.isrequired' }),
      dataIndex: 'required',

      valueEnum: {
        false: {
          text: intl.formatMessage({
            id: 'content.module.field.isrequired.no',
          }),
          status: 'Default',
        },
        true: {
          text: intl.formatMessage({
            id: 'content.module.field.isrequired.yes',
          }),
          status: 'Success',
        },
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      render: (text: any, record, index) => (
        <Space size={20}>
          {!record.is_system && (
            <>
              <a
                onClick={() => {
                  setCurrentField(record);
                  setEditVisible(true);
                }}
              >
                <FormattedMessage id="setting.action.edit" />
              </a>
              <a
                className="text-red"
                onClick={() => {
                  handleRemoveItem(record, index);
                }}
              >
                <FormattedMessage id="setting.system.delete" />
              </a>
            </>
          )}
        </Space>
      ),
    },
  ];

  return (
    <>
      <ModalForm
        width={1000}
        title={intl.formatMessage({ id: 'content.place.setting' })}
        open={props.open}
        onOpenChange={(flag) => {
          if (!flag) {
            props.onCancel();
          }
        }}
        formRef={formRef}
        onFinish={handleSaveSetting}
      >
        {fetched && (
          <div>
            <ProFormRadio.Group
              name="open"
              label={intl.formatMessage({ id: 'content.place.setting.enable' })}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.disable',
                  }),
                  value: false,
                },
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.enabled',
                  }),
                  value: true,
                },
              ]}
              fieldProps={{
                onChange: handleChangeOpen,
              }}
            />
            <ProFormRadio.Group
              name="url_type"
              label={intl.formatMessage({ id: 'content.place.setting.url-type' })}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.url-type.none',
                  }),
                  value: '',
                },
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.url-type.subdomain',
                  }),
                  value: 'subdomain',
                },
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.url-type.directory',
                  }),
                  value: 'directory',
                },
              ]}
            />
            <ProFormRadio.Group
              name="content_type"
              label={intl.formatMessage({
                id: 'content.place.setting.content-type',
              })}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.content-type.default',
                  }),
                  value: '',
                },
                {
                  label: intl.formatMessage({
                    id: 'content.place.setting.content-type.reuse-all',
                  }),
                  value: 'full',
                },
              ]}
              extra={intl.formatMessage({
                id: 'content.place.setting.content-type.description',
              })}
            />
            <ProFormText
              name="batch_theme"
              label={intl.formatMessage({
                id: 'content.place.setting.batch-theme',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.batch-theme.extra',
              })}
            />
            <ProFormSwitch
              name="subsite_json_ld"
              label={intl.formatMessage({
                id: 'content.place.setting.subsite-json-ld',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.subsite-json-ld.extra',
              })}
            />
            <ProFormSwitch
              name="subsite_llms"
              label={intl.formatMessage({
                id: 'content.place.setting.subsite-llms',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.subsite-llms.extra',
              })}
            />
            <ProFormSwitch
              name="area_sites_page"
              label={intl.formatMessage({
                id: 'content.place.setting.area-sites-page',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.area-sites-page.extra',
              })}
            />
            <ProFormSwitch
              name="virtual_long_tail"
              initialValue={false}
              label={intl.formatMessage({
                id: 'content.place.setting.virtual-long-tail',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.virtual-long-tail.extra',
              })}
            />
            <ProFormDigit
              name="batch_max_sites"
              initialValue={500}
              min={1}
              fieldProps={{ precision: 0 }}
              label={intl.formatMessage({
                id: 'content.place.setting.batch-max-sites',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.batch-max-sites.extra',
              })}
            />
            <ProFormDigit
              name="expiry_noindex"
              min={0}
              fieldProps={{ precision: 0 }}
              label={intl.formatMessage({
                id: 'content.place.setting.expiry-noindex',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.expiry-noindex.extra',
              })}
            />
            <ProFormDigit
              name="expiry_gone"
              min={0}
              fieldProps={{ precision: 0 }}
              label={intl.formatMessage({
                id: 'content.place.setting.expiry-gone',
              })}
              extra={intl.formatMessage({
                id: 'content.place.setting.expiry-gone.extra',
              })}
            />
            <ProTable<any>
              key="fields-table"
              rowKey="name"
              search={false}
              actionRef={actionRef}
              toolBarRender={() => [
                <Button
                  key="add"
                  type="primary"
                  onClick={() => {
                    setCurrentField({
                      type: 'text',
                      required: false,
                      follow_level: false,
                      is_filter: false,
                    });
                    setEditVisible(true);
                  }}
                >
                  <FormattedMessage id="content.module.field.add" />
                </Button>,
              ]}
              tableAlertRender={false}
              tableAlertOptionRender={false}
              request={async () => {
                return {
                  data: setting.fields || [],
                  success: true,
                };
              }}
              columnsState={{
                persistenceKey: 'module-fields-table',
                persistenceType: 'localStorage',
              }}
              columns={columns}
              pagination={false}
            />
          </div>
        )}
      </ModalForm>
      {editVisible && (
        <ModalForm
          width={600}
          title={
            currentField.name
              ? currentField.name +
                intl.formatMessage({ id: 'content.module.field.edit' })
              : intl.formatMessage({ id: 'content.module.field.add' })
          }
          open={editVisible}
          modalProps={{
            onCancel: () => {
              setEditVisible(false);
            },
          }}
          initialValues={currentField}
          layout="horizontal"
          onFinish={async (values) => {
            handleSaveField(values);
          }}
        >
          <ProFormText
            name="name"
            required
            label={intl.formatMessage({ id: 'content.module.field.name' })}
            extra={intl.formatMessage({
              id: 'content.module.field.name.description',
            })}
          />
          <ProFormText
            name="field_name"
            label={intl.formatMessage({
              id: 'content.module.field.field-name',
            })}
            disabled={currentField.field_name ? true : false}
            extra={intl.formatMessage({
              id: 'content.module.field.field-name.description',
            })}
          />
          <ProFormRadio.Group
            name="type"
            label={intl.formatMessage({ id: 'content.module.field.type' })}
            disabled={currentField.field_name ? true : false}
            valueEnum={{
              text: intl.formatMessage({
                id: 'content.module.field.type.text',
              }),
              number: intl.formatMessage({
                id: 'content.module.field.type.number',
              }),
              textarea: intl.formatMessage({
                id: 'content.module.field.type.textarea',
              }),
              editor: intl.formatMessage({
                id: 'content.module.field.type.editor',
              }),
              radio: intl.formatMessage({
                id: 'content.module.field.type.radio',
              }),
              checkbox: intl.formatMessage({
                id: 'content.module.field.type.checkbox',
              }),
              select: intl.formatMessage({
                id: 'content.module.field.type.select',
              }),
              image: intl.formatMessage({
                id: 'content.module.field.type.image',
              }),
              images: intl.formatMessage({
                id: 'content.module.field.type.images',
              }),
              file: intl.formatMessage({
                id: 'content.module.field.type.file',
              }),
              texts: intl.formatMessage({
                id: 'content.module.field.type.texts',
              }),
              archive: intl.formatMessage({
                id: 'content.module.field.type.archive',
              }),
              category: intl.formatMessage({
                id: 'content.module.field.type.category',
              }),
            }}
          />
          <ProFormRadio.Group
            name="required"
            label={intl.formatMessage({
              id: 'content.module.field.isrequired',
            })}
            options={[
              {
                label: intl.formatMessage({
                  id: 'content.module.field.isrequired.no',
                }),
                value: false,
              },
              {
                label: intl.formatMessage({
                  id: 'content.module.field.isrequired.yes',
                }),
                value: true,
              },
            ]}
          />
          <ProFormRadio.Group
            name="follow_level"
            label={intl.formatMessage({ id: 'content.read-level.name' })}
            options={[
              {
                label: intl.formatMessage({
                  id: 'content.module.field.level.none',
                }),
                value: false,
              },
              {
                label: intl.formatMessage({
                  id: 'content.module.field.level.follow',
                }),
                value: true,
              },
            ]}
          />
          <ProFormRadio.Group
            name="is_filter"
            label={intl.formatMessage({ id: 'content.module.field.isfilter' })}
            options={[
              {
                label: intl.formatMessage({
                  id: 'content.module.field.isfilter.no',
                }),
                value: false,
              },
              {
                label: intl.formatMessage({
                  id: 'content.module.field.isfilter.yes',
                }),
                value: true,
              },
            ]}
            extra={intl.formatMessage({
              id: 'content.module.field.isfilter.description',
            })}
          />
          <ProFormTextArea
            label={intl.formatMessage({ id: 'content.param.default' })}
            name="content"
            fieldProps={{
              rows: 4,
            }}
            extra={intl.formatMessage({
              id: 'content.module.field.default.description',
            })}
          />
        </ModalForm>
      )}
    </>
  );
};

export default PlaceSetting;
