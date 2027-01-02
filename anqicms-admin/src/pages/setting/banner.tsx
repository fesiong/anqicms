import AttachmentSelect from '@/components/attachment';
import NewContainer from '@/components/NewContainer';
import PageHelp from '@/components/PageHelp';
import {
  deleteSettingBanner,
  getSettingBanners,
  saveSettingBanner,
  sortSettingBanner,
} from '@/services';
import { PlusOutlined } from '@ant-design/icons';
import {
  ActionType,
  ModalForm,
  ProColumns,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
  ProTable,
} from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  Button,
  Card,
  Divider,
  Image,
  Input,
  InputRef,
  message,
  Modal,
  Space,
} from 'antd';
import React, { useEffect, useRef, useState } from 'react';

const SettingBannerFrom: React.FC<any> = () => {
  const actionRef = useRef<ActionType>();
  const [editingBanner, setEditingBanner] = useState<any>({});
  const [modalVisible, setModalVisible] = useState<boolean>(false);
  const [banners, setBanners] = useState<any[]>([]);
  const [currentType, setCurrentType] = useState<string>('default');
  const [newKey, setNewKey] = useState<string>('');
  const intl = useIntl();

  const [name, setName] = useState('');
  const inputRef = useRef<InputRef>(null);

  const onNameChange = (event: React.ChangeEvent<HTMLInputElement>) => {
    setName(event.target.value);
  };

  const addItem = (
    e: React.MouseEvent<HTMLButtonElement | HTMLAnchorElement>,
  ) => {
    e.preventDefault();
    if (!name) {
      message.error(intl.formatMessage({ id: 'setting.banner.name.require' }));
      return;
    }
    setBanners([...banners, { type: name, list: [] }]);
    setName('');
    setTimeout(() => {
      inputRef.current?.focus();
    }, 0);
  };

  const getBanners = async () => {
    getSettingBanners().then((res) => {
      let data = res.data || [];
      setBanners(data);
      if (currentType === 'default' && data.length > 0) {
        setCurrentType(data[0].type);
      }
    });
  };

  const onTabChange = (key: string) => {
    getBanners().then(() => {
      setNewKey(key);
    });
  };

  useEffect(() => {
    getBanners();
  }, []);

  const editBanner = (row: any) => {
    setEditingBanner(row);
    setModalVisible(true);
  };

  const removeBanner = (row: any) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'setting.banner.confirm-delete' }),
      onOk: () => {
        deleteSettingBanner(row).then((res) => {
          message.success(res.msg);
          getBanners();
          actionRef.current?.reload();
        });
      },
    });
  };

  // 顺序就是后端列表的数组顺序：把当前分组的 id 按新顺序整份提交。
  const moveBanner = (row: any, offset: number) => {
    const group = banners.find((item: any) => item.type === currentType);
    const list = group?.list || [];
    const from = list.findIndex((item: any) => item.id === row.id);
    const to = from + offset;
    if (from < 0 || to < 0 || to >= list.length) {
      return;
    }
    const ids = list.map((item: any) => item.id);
    [ids[from], ids[to]] = [ids[to], ids[from]];

    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    sortSettingBanner({ type: currentType, ids })
      .then((res) => {
        if (res.code !== 0) {
          message.error(res.msg);
          return;
        }
        message.success(res.msg);
        getBanners();
      })
      .catch((err) => {
        console.log(err);
      })
      .finally(() => {
        hide();
      });
  };

  const handleSelectLogo = (row: any) => {
    editingBanner.logo = row.file_path;
    setEditingBanner(Object.assign({}, editingBanner));
  };

  const handleRemoveLogo = (e: any) => {
    e.stopPropagation();
    editingBanner.logo = '';
    setEditingBanner(Object.assign({}, editingBanner));
  };

  const handleShowAdd = () => {
    setEditingBanner({});
    setModalVisible(true);
  };

  const onBannerSubmit = async (data: any) => {
    let values = Object.assign(editingBanner, data);
    const hide = message.loading(
      intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    if (!values.type) {
      values['type'] = 'default';
    }
    saveSettingBanner(values)
      .then((res) => {
        message.success(res.msg);
        setModalVisible(false);
        getBanners();
        actionRef.current?.reload();
      })
      .catch((err) => {
        console.log(err);
      })
      .finally(() => {
        hide();
      });
  };

  const columns: ProColumns<any>[] = [
    {
      title: intl.formatMessage({ id: 'setting.banner.logo' }),
      dataIndex: 'logo',
      width: 800,
      render: (_, record) => (
        <div className="text-center">
          <Image
            src={record.logo}
            style={{ height: 150, objectFit: 'contain' }}
          ></Image>
        </div>
      ),
    },
    {
      title: intl.formatMessage({ id: 'setting.banner.name-link' }),
      dataIndex: 'link',
      width: 800,
      render: (_, record) => (
        <div>
          <div>
            <FormattedMessage id="setting.banner.link" />
            {record.link}
          </div>
          <div>
            <FormattedMessage id="setting.banner.alt" />
            {record.alt}
          </div>
          <div>
            <FormattedMessage id="setting.banner.description" />
            {record.description}
          </div>
        </div>
      ),
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      valueType: 'option',
      width: 260,
      render: (_, record, index) => {
        const group = banners.find((item: any) => item.type === currentType);
        const total = group?.list?.length || 0;
        const isFirst = index === 0;
        const isLast = index === total - 1;
        return (
          <Space size={12}>
            <a
              key="up"
              onClick={() => moveBanner(record, -1)}
              style={{
                opacity: isFirst ? 0.4 : 1,
                pointerEvents: isFirst ? 'none' : 'auto',
              }}
            >
              <FormattedMessage id="setting.banner.move-up" />
            </a>
            <a
              key="down"
              onClick={() => moveBanner(record, 1)}
              style={{
                opacity: isLast ? 0.4 : 1,
                pointerEvents: isLast ? 'none' : 'auto',
              }}
            >
              <FormattedMessage id="setting.banner.move-down" />
            </a>
            <a
              key="edit"
              onClick={() => {
                editBanner(record);
              }}
            >
              <FormattedMessage id="setting.action.edit" />
            </a>
            <a
              className="text-red"
              key="delete"
              onClick={async () => {
                removeBanner(record);
              }}
            >
              <FormattedMessage id="setting.system.delete" />
            </a>
          </Space>
        );
      },
    },
  ];

  return (
    <NewContainer onTabChange={(key) => onTabChange(key)}>
      <PageHelp
        title={intl.formatMessage({ id: 'setting.help.banner.title' })}
        description={intl.formatMessage({
          id: 'setting.help.banner.description',
        })}
      />
      <Card
        key={newKey}
        activeTabKey={currentType}
        onTabChange={(tabKey) => setCurrentType(tabKey)}
        tabList={banners.map((item: any) => ({
          key: item.type,
          label: item.type,
        }))}
      >
        {banners.map((item: any, index: number) =>
          item.type === currentType ? (
            <ProTable
              key={index}
              toolBarRender={() => {
                return [
                  <Button key="add" onClick={handleShowAdd}>
                    <FormattedMessage id="setting.action.add" />
                  </Button>,
                ];
              }}
              rowKey="id"
              headerTitle={
                currentType +
                intl.formatMessage({ id: 'setting.banner.group-list' })
              }
              columnsState={{
                persistenceKey: 'banner-table',
                persistenceType: 'localStorage',
              }}
              columns={columns}
              actionRef={actionRef}
              search={false}
              dataSource={item.list}
              pagination={false}
            />
          ) : null,
        )}
        {modalVisible && (
          <ModalForm
            width={600}
            title={intl.formatMessage({ id: 'setting.banner.banner' })}
            open={modalVisible}
            modalProps={{
              onCancel: () => setModalVisible(false),
            }}
            initialValues={editingBanner}
            onFinish={onBannerSubmit}
          >
            <ProFormSelect
              name="type"
              label={intl.formatMessage({ id: 'setting.banner.group' })}
              options={banners.map((a: any) => ({
                label: a.type,
                value: a.type,
              }))}
              fieldProps={{
                dropdownRender: (menu) => (
                  <>
                    {menu}
                    <Divider style={{ margin: '8px 0' }} />
                    <Space style={{ padding: '0 8px 4px' }}>
                      <Input
                        placeholder={intl.formatMessage({
                          id: 'setting.banner.group.placeholder',
                        })}
                        ref={inputRef}
                        value={name}
                        onChange={onNameChange}
                        onKeyDown={(e) => e.stopPropagation()}
                      />
                      <Button
                        type="text"
                        icon={<PlusOutlined />}
                        onClick={addItem}
                      >
                        {intl.formatMessage({ id: 'setting.banner.group.add' })}
                      </Button>
                    </Space>
                  </>
                ),
              }}
            />
            <ProFormText
              label={intl.formatMessage({ id: 'setting.banner.logo-name' })}
            >
              <AttachmentSelect onSelect={handleSelectLogo} open={false}>
                <div className="ant-upload-item">
                  {editingBanner.logo ? (
                    <>
                      <img src={editingBanner.logo} style={{ width: '100%' }} />
                      <a className="delete" onClick={handleRemoveLogo}>
                        <FormattedMessage id="setting.system.delete" />
                      </a>
                    </>
                  ) : (
                    <div className="add">
                      <PlusOutlined />
                      <div style={{ marginTop: 8 }}>
                        <FormattedMessage id="setting.system.upload" />
                      </div>
                    </div>
                  )}
                </div>
              </AttachmentSelect>
            </ProFormText>
            <ProFormText
              name="link"
              label={intl.formatMessage({ id: 'setting.banner.link-name' })}
            />
            <ProFormText
              name="alt"
              label={intl.formatMessage({ id: 'setting.banner.alt-name' })}
            />
            <ProFormTextArea
              name="description"
              label={intl.formatMessage({
                id: 'setting.banner.description-name',
              })}
            />
          </ModalForm>
        )}
      </Card>
    </NewContainer>
  );
};

export default SettingBannerFrom;
