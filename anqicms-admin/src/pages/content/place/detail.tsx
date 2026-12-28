import NewContainer from '@/components/NewContainer';
import ArchivePicker from '@/components/archiveSearch/ArchivePicker';
import AiGenerate from '@/components/aiGenerate';
import AiGetTdk from '@/components/aitdk';
import AttachmentSelect from '@/components/attachment';
import CustomFieldTextsEditor from '@/components/customFieldTexts';
import CollapseItem from '@/components/collaspeItem';
import {
  anqiExtractDescription,
  getArchives,
  getCategories,
  getDesignTemplateFiles,
  getSettingContent,
} from '@/services';
import {
  getGeoBusinessList,
  getPlaceInfo,
  getPlaceSetting,
  savePlace,
} from '@/services/place';
import {
  DeleteOutlined,
  LeftOutlined,
  PlusOutlined,
  RightOutlined,
} from '@ant-design/icons';
import {
  ProForm,
  ProFormCheckbox,
  ProFormDateTimePicker,
  ProFormDigit,
  ProFormInstance,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import {
  Button,
  Card,
  Col,
  Image,
  message,
  Modal,
  Row,
  Space,
  Tag,
} from 'antd';
import dayjs from 'dayjs';
import React, { lazy, Suspense, useEffect, useRef, useState } from 'react';
import RegionSearchSelect from './components/regionSearchSelect';
import './index.less';
const MarkdownEditor = lazy(() => import('@/components/markdown'));
const NewAiEditor = lazy(() => import('@/components/newAiEditor'));
const SimpleEditor = lazy(() => import('@/components/simpleEditor'));

const PlaceDetail: React.FC = () => {
  const formRef = useRef<ProFormInstance>();
  const intl = useIntl();
  const [content, setContent] = useState<string>('');
  const [contentSetting, setContentSetting] = useState<any>({});
  const [loaded, setLoaded] = useState<boolean>(false);
  const [place, setPlace] = useState<any>({});
  const [placeLogo, setPlaceLogo] = useState<string>('');
  const [newKey, setNewKey] = useState<string>('');
  const [setting, setSetting] = useState<any>({});
  const [extraContent, setExtraContent] = useState<any>({});
  const [searchArchives, setSearchArchives] = useState<any[]>([
    {
      id: 0,
      title: intl.formatMessage({
        id: 'content.parent_id.empty',
      }),
    },
  ]);
  const [categories, setCategories] = useState<any[]>([]);
  const [selectedArchives, setSelectedArchives] = useState<any[]>([]);
  const editorRef = useRef<any>(null);
  const [aiTitle, setAiTitle] = useState<string>('');
  const [aiVisible, setAiVisible] = useState<boolean>(false);
  const [aiTdkVisible, setAiTdkVisible] = useState<boolean>(false);
  const [businesses, setBusinesses] = useState<any[]>([]);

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
    const searchParams = new URLSearchParams(window.location.search);
    let id = searchParams.get('id') || 0;
    if (id === 'new') {
      id = 0;
    }
    const res1 = await getPlaceInfo({ id: id });
    const placeData = res1?.data || {};
    if (typeof placeData.extra === 'undefined' || placeData.extra === null) {
      placeData.extra = {};
    }
    placeData.published_moment =
      Number(placeData.published_at || 0) > 0
        ? dayjs(Number(placeData.published_at) * 1000)
        : null;
    placeData.expire_moment =
      Number(placeData.expire_at || 0) > 0
        ? dayjs(Number(placeData.expire_at) * 1000)
        : null;
    const resBiz = await getGeoBusinessList({ status: -1 });
    setBusinesses(resBiz?.data || []);
    setPlace(placeData);
    setPlaceLogo(res1?.data?.logo || '');
    setContent(res1?.data?.content || '');
    const resSetting = await getPlaceSetting();
    const placeSetting = resSetting?.data || { fields: [] };
    setSetting(placeSetting);
    let extraContent: any = {};
    let arcIds = [];
    // eslint-disable-next-line guard-for-in
    for (let i in placeSetting.fields || []) {
      let field = placeSetting.fields[i];
      if (field.type === 'editor') {
        extraContent[field.field_name] =
          placeData.extra?.[field.field_name] || '';
      } else if (
        field.type === 'archive' &&
        placeData.extra?.[field.field_name]?.length > 0
      ) {
        arcIds.push(...placeData.extra[field.field_name]);
      }
    }
    setExtraContent(extraContent);
    getSelectedArchives(arcIds);
    getCategories().then((res) => {
      setCategories(res.data || []);
    });

    const res2 = await getSettingContent();
    setContentSetting(res2.data || {});
    setLoaded(true);
  };

  useEffect(() => {
    initData();
  }, []);

  const onTabChange = (key: string) => {
    setLoaded(false);
    initData().then(() => {
      setNewKey(key);
    });
  };

  const handleSelectLogo = (row: any) => {
    setPlaceLogo(row.file_path);
    message.success(
      intl.formatMessage({ id: 'setting.system.upload-success' }),
    );
  };

  const handleCleanLogo = (e: any) => {
    e.stopPropagation();
    setPlaceLogo('');
  };

  const onSubmit = async (values: any) => {
    let placeInfo = Object.assign(place, values);
    // 清空 ProFormDateTimePicker 时 transform 不会运行，需显式归零，
    // 否则 Object.assign 会保留 place 里的旧时间戳，清空不生效。
    placeInfo.published_at = values.published_at ?? 0;
    placeInfo.expire_at = values.expire_at ?? 0;
    placeInfo.content = content;
    placeInfo.logo = placeLogo;
    if (placeInfo.title === '') {
      message.error(intl.formatMessage({ id: 'content.title.required' }));
      return;
    }
    // eslint-disable-next-line guard-for-in
    for (let field in extraContent) {
      if (!placeInfo.extra?.[field]) {
        placeInfo.extra[field] = null;
      }
      placeInfo.extra[field] = extraContent[field];
    }
    const res = await savePlace(placeInfo);
    if (res.code === 0) {
      message.info(res.msg);
      history.back();
    } else {
      message.error(res.msg);
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === 's' && (event.ctrlKey || event.metaKey)) {
      const values = formRef.current?.getFieldsFormatValue?.();
      // 自动保存
      onSubmit(values);

      event.preventDefault();
    }
  };

  const handleCleanExtraField = (field: string) => {
    const extra: any = {};
    extra[field] = null;
    formRef.current?.setFieldsValue({ extra });

    delete place.extra[field];
    setPlace((prev: any) => ({
      ...prev,
      extra: {
        ...place.extra,
      },
    }));
  };

  const handleUploadExtraField = (field: string, row: any) => {
    const extra: any = {};
    extra[field] = row.file_path;
    formRef.current?.setFieldsValue({ extra });
    if (!place.extra[field]) {
      place.extra[field] = null;
    }
    place.extra[field] = row.file_path;

    setPlace((prev: any) => ({
      ...prev,
      extra: {
        ...place.extra,
      },
    }));
  };

  const handleCleanExtraFieldItem = (field: string, index: number) => {
    place.extra[field]?.splice(index, 1);
    const extra: any = {};
    extra[field] = place.extra[field];
    formRef?.current?.setFieldsValue({ extra });

    setPlace((prev: any) => ({
      ...prev,
      extra: {
        ...place.extra,
      },
    }));
  };

  const handleUploadExtraFieldItem = (field: string, rows: any) => {
    console.log(place.extra);
    if (!place.extra[field]) {
      place.extra[field] = [];
    }
    for (const row of rows) {
      let exists = false;
      for (const i in place.extra[field]) {
        if (place.extra[field][i] === row.file_path) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        place.extra[field].push(row.file_path);
      }
    }
    const extra: any = {};
    extra[field] = place.extra[field];
    formRef?.current?.setFieldsValue({ extra });

    setPlace((prev: any) => ({
      ...prev,
      extra: {
        ...place.extra,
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
      const temp = place.extra[field][index];
      place.extra[field][index] = place.extra[field][index - 1];
      place.extra[field][index - 1] = temp;
    } else {
      if (index >= place.extra[field].length - 1) {
        return;
      }
      const temp = place.extra[field][index];
      place.extra[field][index] = place.extra[field][index + 1];
      place.extra[field][index + 1] = temp;
    }
    setPlace((prev: any) => ({
      ...prev,
      extra: {
        ...place.extra,
      },
    }));
  };

  // texts 字段的统一入口：子组件回传序列化后的条目数组，state 与表单同步更新
  const onChangeExtraTexts = (field: string, list: any[]) => {
    const nextExtra = { ...(place.extra || {}), [field]: list };
    setPlace((prev: any) => ({ ...prev, extra: nextExtra }));
    const extra: any = {};
    extra[field] = list;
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
  const updateExtraContent = async (field: string, html: string) => {
    extraContent[field] = html;
    setExtraContent(extraContent);
  };

  const aiGenerateArticle = () => {
    const values = formRef.current?.getFieldsFormatValue?.() || {};
    setAiTitle(values.title);
    setAiVisible(true);
  };

  const aiTdkGenerate = () => {
    setAiTdkVisible(true);
  };

  const onFinishAiGenerate = async (values: any) => {
    setAiVisible(false);
    formRef.current?.setFieldsValue({ title: values.title });
    //
    let content = values.content.trim();
    setContent(content);
    editorRef.current?.setInnerContent(content);
  };

  const onFinishAiTdk = async (values: any) => {
    setAiTdkVisible(false);
    let data: any = {};
    if (values.title?.length > 0) {
      data.seo_title = values.title;
    }
    if (values.keywords?.length > 0) {
      data.keywords = values.keywords;
    }
    if (values.description?.length > 0) {
      data.description = values.description;
    }
    formRef.current?.setFieldsValue(data);
  };

  const handleExtractDescription = () => {
    if (content.length < 100) {
      message.error(
        intl.formatMessage({
          id: 'content.archive.content.length.error',
        }),
      );
      return false;
    }
    Modal.confirm({
      title: intl.formatMessage({
        id: 'content.archive.extract.description',
      }),
      content: intl.formatMessage({
        id: 'content.archive.extract.description.content',
      }),
      onOk: () => {
        anqiExtractDescription({
          text: content,
        })
          .then((res) => {
            if (res.code === 0) {
              formRef?.current?.setFieldsValue({
                description: res.data,
              });
            } else {
              message.info(res.msg);
            }
          })
          .catch((err) => {
            message.error(
              err.msg ||
                intl.formatMessage({
                  id: 'content.submit.failure',
                }),
            );
          });
      },
    });
  };

  const levelLabel = (level: number) => {
    const safe = level === 1 || level === 2 ? level : 0;
    return intl.formatMessage({ id: `content.place.level.${safe}` });
  };

  const businessOptions = (businesses || []).map((item: any) => ({
    label: `${item.name} (${item.pinyin_code})`,
    value: item.id,
  }));

  return (
    <NewContainer
      onTabChange={(key) => onTabChange(key)}
      title={
        place.id > 0
          ? intl.formatMessage({ id: 'content.place.edit' })
          : intl.formatMessage({ id: 'content.place.add' })
      }
    >
      <Card key={newKey} onKeyDown={handleKeyDown}>
        {loaded && (
          <ProForm
            formRef={formRef}
            initialValues={place}
            layout="horizontal"
            onFinish={onSubmit}
          >
            <Row gutter={20}>
              <Col sm={18} xs={24}>
                <ProFormText
                  name="title"
                  label={intl.formatMessage({ id: 'content.place.title' })}
                />
                <ProFormText
                  name="keywords"
                  label={intl.formatMessage({ id: 'content.keywords.name' })}
                  extra={intl.formatMessage({
                    id: 'content.keywords.description',
                  })}
                />
                <ProFormTextArea
                  name="description"
                  label={intl.formatMessage({ id: 'content.description.name' })}
                  extra={
                    <div className="mt-small">
                      <Space size={20}>
                        <span
                          className="link extract-tag"
                          onClick={aiTdkGenerate}
                        >
                          <FormattedMessage id="component.aitdk.btn.generate" />
                        </span>
                        <span
                          className="link extract-tag"
                          onClick={handleExtractDescription}
                        >
                          <FormattedMessage id="content.description.extract" />
                        </span>
                      </Space>
                    </div>
                  }
                />
                {setting.fields && (
                  <CollapseItem
                    header={intl.formatMessage({
                      id: 'content.param.extra-fields',
                    })}
                    open
                    showArrow
                    key="2"
                  >
                    <Row gutter={20}>
                      {setting.fields.map(
                        (item: any, index: number) =>
                          item.type !== 'editor' && (
                            <Col
                              sm={
                                item.type === 'timeline' ||
                                item.type === 'images' ||
                                item.type === 'texts'
                                  ? 24
                                  : 12
                              }
                              xs={24}
                              key={index}
                            >
                              {item.type === 'text' ? (
                                <ProFormText
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                  required={item.required ? true : false}
                                  placeholder={
                                    item.content &&
                                    intl.formatMessage({
                                      id: 'content.param.default',
                                    }) + item.content
                                  }
                                />
                              ) : item.type === 'number' ? (
                                <ProFormDigit
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                  required={item.required ? true : false}
                                  placeholder={
                                    item.content &&
                                    intl.formatMessage({
                                      id: 'content.param.default',
                                    }) + item.content
                                  }
                                />
                              ) : item.type === 'textarea' ? (
                                <ProFormTextArea
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                  required={item.required ? true : false}
                                  placeholder={
                                    item.content &&
                                    intl.formatMessage({
                                      id: 'content.param.default',
                                    }) + item.content
                                  }
                                />
                              ) : item.type === 'editor' ? (
                                ''
                              ) : item.type === 'radio' ? (
                                <ProFormRadio.Group
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                  request={async () => {
                                    const tmpData = item.content.split('\n');
                                    const data = [];
                                    for (const item1 of tmpData) {
                                      data.push({
                                        label: item1,
                                        value: item1,
                                      });
                                    }
                                    return data;
                                  }}
                                />
                              ) : item.type === 'checkbox' ? (
                                <ProFormCheckbox.Group
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                  request={async () => {
                                    const tmpData = item.content.split('\n');
                                    const data = [];
                                    for (const item1 of tmpData) {
                                      data.push({
                                        label: item1,
                                        value: item1,
                                      });
                                    }
                                    return data;
                                  }}
                                />
                              ) : item.type === 'select' ? (
                                <ProFormSelect
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                  request={async () => {
                                    const tmpData = item.content.split('\n');
                                    const data = [];
                                    for (const item1 of tmpData) {
                                      data.push({
                                        label: item1,
                                        value: item1,
                                      });
                                    }
                                    return data;
                                  }}
                                />
                              ) : item.type === 'image' ? (
                                <ProFormText
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                >
                                  {place.extra?.[item.field_name] ? (
                                    <div className="ant-upload-item">
                                      <Image
                                        preview={{
                                          src: place.extra[item.field_name],
                                        }}
                                        src={place.extra[item.field_name]}
                                      />
                                      <span
                                        className="delete"
                                        onClick={() =>
                                          handleCleanExtraField(item.field_name)
                                        }
                                      >
                                        <DeleteOutlined />
                                      </span>
                                    </div>
                                  ) : (
                                    <AttachmentSelect
                                      onSelect={(row) =>
                                        handleUploadExtraField(
                                          item.field_name,
                                          row,
                                        )
                                      }
                                      open={false}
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
                                  )}
                                </ProFormText>
                              ) : item.type === 'images' ? (
                                <ProFormText
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                >
                                  {place.extra?.[item.field_name]?.length
                                    ? place.extra[item.field_name]?.map(
                                        (inner: string, idx: number) => (
                                          <div
                                            className="ant-upload-item"
                                            key={idx}
                                          >
                                            <Image
                                              preview={{
                                                src: inner,
                                              }}
                                              src={inner}
                                            />
                                            <div className="ant-upload-item-action">
                                              <Tag
                                                onClick={() =>
                                                  handleMoveExtraFieldItem(
                                                    item.field_name,
                                                    idx,
                                                    'up',
                                                  )
                                                }
                                              >
                                                <LeftOutlined />
                                              </Tag>
                                              <Tag
                                                color="red"
                                                onClick={() =>
                                                  handleCleanExtraFieldItem(
                                                    item.field_name,
                                                    idx,
                                                  )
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
                                      handleUploadExtraFieldItem(
                                        item.field_name,
                                        rows,
                                      )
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
                                  name={['extra', item.field_name]}
                                  label={item.name}
                                >
                                  {place.extra?.[item.field_name] ? (
                                    <div className="ant-upload-item ant-upload-file">
                                      <span>
                                        {place.extra[item.field_name]}
                                      </span>
                                      <span
                                        className="delete"
                                        onClick={() =>
                                          handleCleanExtraField(item.field_name)
                                        }
                                      >
                                        <DeleteOutlined />
                                      </span>
                                    </div>
                                  ) : (
                                    <AttachmentSelect
                                      onSelect={(row) =>
                                        handleUploadExtraField(
                                          item.field_name,
                                          row,
                                        )
                                      }
                                      open={false}
                                    >
                                      <Button>
                                        <FormattedMessage id="setting.system.upload" />
                                      </Button>
                                    </AttachmentSelect>
                                  )}
                                </ProFormText>
                              ) : item.type === 'texts' ? (
                                <CustomFieldTextsEditor
                                  field={item}
                                  value={place.extra?.[item.field_name] || []}
                                  onChange={(list: any[]) =>
                                    onChangeExtraTexts(item.field_name, list)
                                  }
                                />
                              ) : item.type === 'archive' ? (
                                <ProForm.Item
                                  label={item.name}
                                  name={['extra', item.field_name]}
                                >
                                  <ArchivePicker />
                                </ProForm.Item>
                              ) : item.type === 'category' ? (
                                <ProFormText label={item.name}>
                                  <ProFormSelect
                                    showSearch
                                    name={['extra', item.field_name]}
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
                                                  ?.map(
                                                    (parent: any) =>
                                                      parent.title,
                                                  )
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
                                      filterOption: (
                                        input: string,
                                        option: any,
                                      ) =>
                                        (option?.title ?? option?.label)
                                          .toLowerCase()
                                          .includes(input.toLowerCase()),
                                    }}
                                  />
                                </ProFormText>
                              ) : null}
                            </Col>
                          ),
                      )}
                    </Row>
                    {setting.fields?.map(
                      (item: any, index: number) =>
                        item.type === 'editor' && (
                          <ProFormText
                            key={index}
                            label={item.name}
                            required={item.required ? true : false}
                            extra={
                              item.content &&
                              intl.formatMessage({
                                id: 'content.param.default',
                              }) + item.content
                            }
                          >
                            {contentSetting.editor === 'markdown' ? (
                              <Suspense
                                fallback={<div style={{ height: 500 }} />}
                              >
                                <MarkdownEditor
                                  className="mb-normal"
                                  setContent={(html) =>
                                    updateExtraContent(item.field_name, html)
                                  }
                                  content={extraContent[item.field_name] || ''}
                                  ref={null}
                                />
                              </Suspense>
                            ) : contentSetting.editor === 'simple' ? (
                              <Suspense
                                fallback={<div style={{ height: 500 }} />}
                              >
                                <SimpleEditor
                                  className="mb-normal"
                                  setContent={(html) =>
                                    updateExtraContent(item.field_name, html)
                                  }
                                  content={extraContent[item.field_name] || ''}
                                  ref={null}
                                />
                              </Suspense>
                            ) : (
                              <Suspense
                                fallback={<div style={{ height: 500 }} />}
                              >
                                <NewAiEditor
                                  className="mb-normal"
                                  setContent={(html) =>
                                    updateExtraContent(item.field_name, html)
                                  }
                                  content={extraContent[item.field_name] || ''}
                                  key={item.field_name}
                                  field={item.field_name}
                                  ref={null}
                                />
                              </Suspense>
                            )}
                          </ProFormText>
                        ),
                    )}
                  </CollapseItem>
                )}
                {contentSetting.editor === 'markdown' ? (
                  <Suspense fallback={<div style={{ height: 500 }} />}>
                    <MarkdownEditor
                      className="mb-normal"
                      setContent={async (html: string) => {
                        setContent(html);
                      }}
                      content={content}
                      ref={editorRef}
                    />
                  </Suspense>
                ) : contentSetting.editor === 'simple' ? (
                  <Suspense fallback={<div style={{ height: 500 }} />}>
                    <SimpleEditor
                      className="mb-normal"
                      setContent={async (html: string) => {
                        setContent(html);
                      }}
                      content={content}
                      ref={editorRef}
                    />
                  </Suspense>
                ) : (
                  <Suspense fallback={<div style={{ height: 500 }} />}>
                    <NewAiEditor
                      className="mb-normal"
                      setContent={async (html: string) => {
                        setContent(html);
                      }}
                      key="content"
                      field="content"
                      ref={editorRef}
                      content={content}
                    />
                  </Suspense>
                )}
              </Col>
              <Col sm={6} xs={24}>
                <div className="mb-normal">
                  <Row gutter={[16, 16]}>
                    <Col span={12}>
                      <Button
                        block
                        type="primary"
                        onClick={() => {
                          onSubmit(formRef.current?.getFieldsFormatValue?.());
                        }}
                      >
                        <FormattedMessage id="content.submit.ok" />
                      </Button>
                    </Col>
                    <Col span={12}>
                      <Button
                        block
                        onClick={() => {
                          history.back();
                        }}
                      >
                        <FormattedMessage id="design.back" />
                      </Button>
                    </Col>
                    <Col span={12}>
                      <Button
                        block
                        onClick={() => {
                          aiGenerateArticle();
                        }}
                      >
                        <FormattedMessage id="content.submit.aigenerate" />
                      </Button>
                    </Col>
                    <Col span={12}>
                      <Button
                        block
                        onClick={() => {
                          aiTdkGenerate();
                        }}
                      >
                        <FormattedMessage id="component.aitdk.btn.generate" />
                      </Button>
                    </Col>
                  </Row>
                </div>
                <Card
                  className="aside-card"
                  size="small"
                  title={intl.formatMessage({ id: 'content.category.thumb' })}
                >
                  {placeLogo ? (
                    <div className="ant-upload-item">
                      <Image
                        preview={{
                          src: placeLogo,
                        }}
                        src={placeLogo}
                      />
                      <span className="delete" onClick={handleCleanLogo}>
                        <DeleteOutlined />
                      </span>
                    </div>
                  ) : (
                    <AttachmentSelect onSelect={handleSelectLogo} open={false}>
                      <div className="ant-upload-item">
                        <div className="add">
                          <PlusOutlined />
                          <div style={{ marginTop: 8 }}>
                            <FormattedMessage id="setting.system.upload" />
                          </div>
                        </div>
                      </div>
                    </AttachmentSelect>
                  )}
                </Card>
                <Card
                  className="aside-card"
                  size="small"
                  title={intl.formatMessage({ id: 'content.seo-title.name' })}
                >
                  <ProFormText
                    name="seo_title"
                    placeholder={intl.formatMessage({
                      id: 'content.tags.seo-title.placeholder',
                    })}
                    extra={intl.formatMessage({
                      id: 'content.tags.seo-title.description',
                    })}
                  />
                </Card>
                <Card
                  className="aside-card"
                  size="small"
                  title={intl.formatMessage({ id: 'content.url-token.name' })}
                >
                  <ProFormText
                    name="url_token"
                    placeholder={intl.formatMessage({
                      id: 'content.url-token.placeholder',
                    })}
                    extra={intl.formatMessage({ id: 'content.url-token.tips' })}
                  />
                </Card>
                <Card className="aside-card layout-vertical" size="small">
                  <ProFormDigit
                    name="latitude"
                    label={intl.formatMessage({
                      id: 'content.place.latitude',
                    })}
                  />
                  <ProFormDigit
                    name="longitude"
                    label={intl.formatMessage({
                      id: 'content.place.longitude',
                    })}
                  />
                  <ProFormText
                    name="timezone"
                    label={intl.formatMessage({
                      id: 'content.place.timezone',
                    })}
                  />
                </Card>
                <Card
                  className="aside-card layout-vertical"
                  size="small"
                  title={intl.formatMessage({
                    id: 'content.place.detail.station-fields',
                  })}
                >
                  <ProFormSelect
                    name="biz_id"
                    label={intl.formatMessage({ id: 'content.place.biz' })}
                    options={businessOptions}
                    fieldProps={{
                      showSearch: true,
                      allowClear: true,
                      optionFilterProp: 'label',
                    }}
                  />
                  <ProForm.Item
                    name="region_id"
                    label={intl.formatMessage({
                      id: 'content.place.region',
                    })}
                  >
                    <RegionSearchSelect
                      status={1}
                      placeholder={intl.formatMessage({
                        id: 'content.place.region.keyword.placeholder',
                      })}
                      extraOption={
                        place.region_id
                          ? {
                              value: place.region_id,
                              label:
                                place.region_path ||
                                place.region_name ||
                                `#${place.region_id}`,
                            }
                          : undefined
                      }
                    />
                  </ProForm.Item>
                  <ProForm.Item
                    label={intl.formatMessage({
                      id: 'content.place.level',
                    })}
                  >
                    <Tag>{levelLabel(Number(place.level || 0))}</Tag>
                  </ProForm.Item>
                  <ProFormText
                    name="theme"
                    label={intl.formatMessage({
                      id: 'content.place.batch.theme',
                    })}
                    placeholder={intl.formatMessage({
                      id: 'content.place.batch.theme.placeholder',
                    })}
                    extra={intl.formatMessage({
                      id: 'content.place.batch.theme.extra',
                    })}
                  />
                  <ProFormDateTimePicker
                    name="published_moment"
                    label={intl.formatMessage({
                      id: 'content.place.detail.published-at',
                    })}
                    transform={(value) => ({
                      published_at: value ? dayjs(value).unix() : 0,
                    })}
                  />
                  <ProFormDateTimePicker
                    name="expire_moment"
                    label={intl.formatMessage({
                      id: 'content.place.detail.expire-at',
                    })}
                    extra={intl.formatMessage({
                      id: 'content.place.detail.expire-at.extra',
                    })}
                    transform={(value) => ({
                      expire_at: value ? dayjs(value).unix() : 0,
                    })}
                  />
                </Card>
                <Card
                  className="aside-card"
                  size="small"
                  title={intl.formatMessage({
                    id: 'content.place.template',
                  })}
                >
                  <ProFormSelect
                    showSearch
                    name="template"
                    request={async () => {
                      const res = await getDesignTemplateFiles({});
                      const data = [
                        {
                          path: '',
                          remark: intl.formatMessage({
                            id: 'content.default-template',
                          }),
                        },
                      ].concat(res.data || []);
                      for (const i in data) {
                        if (!data[i].remark) {
                          data[i].remark = data[i].path;
                        } else {
                          data[i].remark =
                            data[i].path + '(' + data[i].remark + ')';
                        }
                      }
                      return data;
                    }}
                    fieldProps={{
                      fieldNames: {
                        label: 'remark',
                        value: 'path',
                      },
                    }}
                    extra={
                      <div>
                        <FormattedMessage id="content.category.default" />:{' '}
                        place/detail.html
                      </div>
                    }
                  />
                </Card>
              </Col>
            </Row>
          </ProForm>
        )}
        {aiVisible && (
          <AiGenerate
            open={aiVisible}
            title={aiTitle}
            editor={contentSetting.editor}
            onCancel={() => setAiVisible(false)}
            onSubmit={onFinishAiGenerate}
          />
        )}
        {aiTdkVisible && (
          <AiGetTdk
            open={aiTdkVisible}
            content={content}
            onCancel={() => setAiTdkVisible(false)}
            onSubmit={onFinishAiTdk}
          />
        )}
      </Card>
    </NewContainer>
  );
};

export default PlaceDetail;
