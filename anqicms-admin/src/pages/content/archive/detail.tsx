import NewContainer from '@/components/NewContainer';
import AiGenerate from '@/components/aiGenerate';
import AiGetTdk from '@/components/aitdk';
import ArchiveSearch from '@/components/archiveSearch';
import ArchivePicker from '@/components/archiveSearch/ArchivePicker';
import AttachmentSelect from '@/components/attachment';
import ImageItem from '@/components/attachment/image';
import CustomFieldTextsEditor from '@/components/customFieldTexts';
import { serializeFilledTextsItems } from '@/components/customFieldTexts/types';
import CollapseItem from '@/components/collaspeItem';
import Keywords from '@/components/keywords';
import SelectColor from '@/components/selectColor';
import {
  anqiExtractDescription,
  anqiExtractKeywords,
  deleteArchive,
  deleteArchiveImage,
  getArchiveInfo,
  getArchives,
  getCategories,
  getCategoryInfo,
  getDesignTemplateFiles,
  getModules,
  getSettingContent,
  pluginGetUserGroups,
  pluginGetUserInfo,
  pluginGeoAi,
  pluginGetUsers,
  saveArchive,
} from '@/services';
import { getPlaces, getPlaceSetting } from '@/services/place';
import { getTags } from '@/services/tag';
import {
  buildPlaceLookupParams,
  buildPlaceSearchParams,
  mergeSelectedPlace,
} from '@/utils/placeSearch';
import { getStore, removeStore, setStore } from '@/utils/store';
import {
  CloseOutlined,
  DeleteOutlined,
  DownOutlined,
  LeftOutlined,
  MoreOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  RightOutlined,
  UpOutlined,
} from '@ant-design/icons';
import {
  ModalForm,
  ProForm,
  ProFormCheckbox,
  ProFormDatePicker,
  ProFormDateTimePicker,
  ProFormDigit,
  ProFormInstance,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
  ProFormTimePicker,
} from '@ant-design/pro-components';
import { FormattedMessage, history, injectIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Badge,
  Button,
  Card,
  Checkbox,
  Col,
  Dropdown,
  Input,
  message,
  Modal,
  Popover,
  Radio,
  Row,
  Space,
  Spin,
  Tag,
} from 'antd';
import dayjs from 'dayjs';
import React from 'react';
import { getRuntimeShopMode } from '@/utils/shopMode';
import './index.less';

// react-intl 不是本项目的直接依赖（pnpm 严格布局下业务侧根本解析不到），
// 为一个类型去引一份带 Context 的运行时库不划算，直接从 umi 的 useIntl 推导。
type IntlShape = ReturnType<typeof useIntl>;
const MarkdownEditor = React.lazy(() => import('@/components/markdown'));
const NewAiEditor = React.lazy(() => import('@/components/newAiEditor'));
const SimpleEditor = React.lazy(() => import('@/components/simpleEditor'));

export type intlProps = {
  intl: IntlShape;
};

class ArchiveForm extends React.Component<intlProps> {
  state: { [key: string]: any } = {
    fetched: false,
    archive: { extra: {}, content: '', flag: [] },
    relations: [],
    extraContent: {},
    extraTexts: {},
    extraTimelines: {},
    content: '',
    modules: [],
    module: { fields: [] },
    contentSetting: {},
    timelineExtraVisible: false,
    timelineField: '',
    timelineItemIndex: -1,
    dragImageIndex: null,

    archiveSearchVisible: false,
    keywordsVisible: false,
    searchedTags: [],
    searchArchives: [
      {
        id: 0,
        title: this.props.intl.formatMessage({
          id: 'content.parent_id.empty',
        }),
      },
    ],
    selectedArchives: [],
    searchUsers: [
      {
        id: 0,
        title: this.props.intl.formatMessage({
          id: 'content.parent_id.empty',
        }),
      },
    ],
    selectedUser: {},
    categories: [],
    placeSetting: {},
    places: [],
    placeSelected: null,
    placeLoading: false,

    geoAiVisible: false,
    geoAiLoading: false,
    geoAiKind: '',
    geoAiResult: null,
    geoAiChecked: false,
    // answer_block 已有摘要时的冲突选择：false=保留现有摘要，true=替换为本次答案。
    geoAiAnswerReplace: false,

    aiVisible: false,
    aiTitle: '',
    aiTdkVisible: false,
    newKey: '',
  };

  loading = false;
  submitted = false;
  defaultContent = '';
  placeSearchTimer: any = null;
  placeRequestSeq = 0;

  formRef = React.createRef<ProFormInstance>();

  editorRef = React.createRef<any>();

  initArchive = async () => {
    try {
      const setting = await getSettingContent();
      this.setState({
        contentSetting: setting.data || {},
      });
    } catch (err) {
      message.error(
        this.props.intl.formatMessage({ id: 'content.networt.error' }),
      );
      return;
    }
    const res = await getModules();
    this.setState(
      {
        // 商城模式产品走 /product 独立管理，这里排除；普通模式产品仍是内容模型
        modules: getRuntimeShopMode()
          ? (res.data || []).filter((item: any) => item.id !== 2)
          : res.data || [],
      },
      () => {
        const searchParams = new URLSearchParams(window.location.search);
        const moduleId = searchParams.get('module_id') || 1;
        let categoryId = Number(searchParams.get('category_id') || 0);
        const copyId = Number(searchParams.get('copyid') || 0);
        const lastCategoryId = getStore('last_category_id') || 0;
        if (categoryId === 0 && lastCategoryId > 0) {
          categoryId = lastCategoryId;
        }
        let id: any = searchParams.get('id') || 0;
        if (id === 'new') {
          id = 0;
        }
        if (id > 0) {
          this.getArchive(Number(id));
        } else {
          if (copyId > 0) {
            this.getArchive(Number(copyId), true);
          } else {
            const archive = getStore('unsaveArchive');
            if (archive) {
              console.log('load store');
              categoryId = archive.category_id;
              if (archive.category_ids?.length > 0) {
                categoryId = archive.category_ids[0];
              }
              let arcIds = [];
              if (archive.parent_id > 0) {
                arcIds.push(archive.parent_id);
              }
              this.getSelectedArchives(arcIds);
              this.setState({
                archive,
              });
              this.loadSelectedPlace(archive.place_id || 0);
            } else {
              this.setState({
                archive: {
                  extra: {},
                  content: '',
                  flag: [],
                  category_id: categoryId,
                },
              });
            }
            this.defaultContent = archive?.content || '';
            this.setState({
              fetched: true,
              content: archive?.content || '',
            });
          }
        }

        if (categoryId > 0) {
          this.getArchiveCategory(Number(categoryId));
        } else {
          // 先默认是文章
          this.getModule(Number(moduleId));
        }
      },
    );
    // 获取分类
    getCategories().then((res) => {
      const list = res.data || [];
      let categories = getRuntimeShopMode()
        ? list.filter((item: any) => item.module_id !== 2)
        : list;
      this.setState({
        categories,
      });
      if (categories.length === 0) {
        Modal.error({
          title: this.props.intl.formatMessage({
            id: 'content.category.error',
          }),
          onOk: () => {
            history.push('/archive/category');
          },
        });
      }
    });
    // placeSetting：分站可能很多，城市选择只拉第一页，后续输入关键词远程搜索。
    getPlaceSetting()
      .then((res) => {
        this.setState(
          {
            placeSetting: res.data || {},
          },
          () => {
            if (this.state.placeSetting.open) {
              this.loadPlaces('');
            }
          },
        );
      })
      .catch(() => {
        this.setState({ placeSetting: {} });
      });
  };

  componentDidMount = async () => {
    this.initArchive();

    window.addEventListener('beforeunload', this.beforeunload);
  };

  onTabChange = (key: string) => {
    this.setState({
      fetched: false,
    });
    this.initArchive().then(() => {
      this.setState({
        newKey: key,
      });
    });
  };

  beforeunload = (e: any) => {
    let archive = this.state.archive;
    if (!archive.id && !this.submitted) {
      console.log('save-store');
      const values = this.formRef.current?.getFieldsFormatValue?.();
      archive.content = this.state.content;
      archive = Object.assign(archive, values);
      if (typeof archive.flag === 'object') {
        archive.flag = archive.flag.join(',');
      }
      setStore('unsaveArchive', archive);
    }
    if (
      this.state.content !== '' &&
      this.state.content !== this.defaultContent
    ) {
      const confirmationMessage = this.props.intl.formatMessage({
        id: 'content.confirm-giveup',
      });
      (e || window.event).returnValue = confirmationMessage;
      return confirmationMessage;
    }

    return null;
  };

  componentWillUnmount() {
    if (this.placeSearchTimer) {
      clearTimeout(this.placeSearchTimer);
      this.placeSearchTimer = null;
    }
    let archive = this.state.archive;
    if (!archive.id && !this.submitted) {
      console.log('save-store');
      const values = this.formRef.current?.getFieldsFormatValue?.();
      archive.content = this.state.content;
      archive = Object.assign(archive, values);
      if (typeof archive.flag === 'object') {
        archive.flag = archive.flag.join(',');
      }
      setStore('unsaveArchive', archive);
    }
    window.removeEventListener('beforeunload', this.beforeunload);
  }

  getArchive = async (id: number, copy?: boolean) => {
    const res = await getArchiveInfo({
      id: id,
    });
    const archive = res.data || { extra: {}, flag: null };
    // 商城模式下产品有独立编辑页；普通模式下产品就是普通文档，留在本页编辑
    if (archive.module_id === 2 && getRuntimeShopMode()) {
      history.replace('/product/detail?id=' + archive.id);
    }
    if (copy) {
      archive.id = 0;
      archive.parent_id = 0;
      archive.url_token = '';
      archive.created_time = 0;
      archive.updated_time = 0;
    }
    // 价格转换为元
    archive.price = archive.price > 0 ? archive.price / 100 : 0;
    if (typeof archive.extra === 'undefined' || archive.extra === null) {
      archive.extra = {};
    }
    let content = archive.data?.content || '';
    archive.flag = archive.flag?.split(',') || [];
    // 复制/新建时 created_time=0，直接 dayjs(0) 会让日期框显示 1970-01-01。
    archive.created_moment =
      Number(archive.created_time) > 0
        ? dayjs(Number(archive.created_time) * 1000)
        : null;
    // 草稿发布时发布时间默认取当前时间（省得忘记改）：草稿的 created_time 只是
    // 存草稿那一刻；已设置未来时间的草稿（定时发布）保留原值。
    if (
      archive.status === 0 &&
      Number(archive.created_time) <= dayjs().unix()
    ) {
      archive.created_moment = dayjs();
    }
    archive.tags = archive.tags?.map((tag: any) => tag.title);
    this.defaultContent = content;
    const module = await this.getModule(archive.module_id);
    let extraContent: any = {};
    for (let i in module.fields) {
      if (module.fields[i].type === 'editor') {
        extraContent[module.fields[i].field_name] =
          archive.extra[module.fields[i].field_name]?.value || '';
      } else if (
        module.fields[i].type === 'date' ||
        module.fields[i].type === 'time' ||
        module.fields[i].type === 'datetime'
      ) {
        archive.extra[module.fields[i].field_name].value =
          archive.extra[module.fields[i].field_name]?.value || null;
      }
    }
    let arcIds = [];
    if (archive.parent_id > 0) {
      arcIds.push(archive.parent_id);
    }
    let extraTimelines: any = {};
    let extraTexts: any = {};
    for (let i in module.fields) {
      if (module.fields[i].type === 'texts') {
        extraTexts[module.fields[i].field_name] =
          archive.extra[module.fields[i].field_name]?.value || [];
      } else if (module.fields[i].type === 'timeline') {
        extraTimelines[module.fields[i].field_name] = archive.extra[
          module.fields[i].field_name
        ]?.value || {
          title: '',
          content: '',
          status: '',
          images: [],
          extra: {},
          items: [],
        };
      } else if (
        module.fields[i].type === 'archive' &&
        archive.extra[module.fields[i].field_name]?.value?.length > 0
      ) {
        arcIds.push(...archive.extra[module.fields[i].field_name]?.value);
      }
    }
    if (archive.user_id > 0) {
      pluginGetUserInfo({
        id: archive.user_id,
      }).then((res) => {
        if (res.data) {
          this.setState({
            selectedUser: res.data,
            searchUsers: [res.data],
          });
        }
      });
    }
    // category_ids 问题
    if (archive.category_id > 0) {
      archive.category_ids = archive.category_ids.filter(
        (catid: number) => catid !== archive.category_id,
      );
    }
    this.getSelectedArchives(arcIds);
    this.getArchiveCategory(archive.category_id);
    this.setState({
      fetched: true,
      archive: archive,
      content: content,
      extraContent: extraContent,
      extraTexts: extraTexts,
      extraTimelines: extraTimelines,
      relations: archive.relations || [],
    });
    this.loadSelectedPlace(archive.place_id || 0);
  };

  handleRemove = async (id: number) => {
    if (!id) {
      return;
    }
    Modal.confirm({
      title: this.props.intl.formatMessage({ id: 'content.delete.confirm' }),
      onOk: async () => {
        const hide = message.loading(
          this.props.intl.formatMessage({ id: 'content.delete.deletting' }),
          0,
        );
        try {
          await deleteArchive({
            id: id,
          });
          hide();
          message.success(
            this.props.intl.formatMessage({ id: 'content.delete.success' }),
          );
          // 跳回上一步
          history.back();

          return true;
        } catch (error) {
          hide();
          message.error(
            this.props.intl.formatMessage({ id: 'content.delete.failure' }),
          );
          return true;
        }
      },
    });
  };

  getSelectedArchives = (arcIds: number[]) => {
    if (arcIds.length > 0) {
      // 存在了再处理
      getArchives({
        id: arcIds.join(','),
        limit: 20,
      }).then((res) => {
        if (res.data) {
          this.setState({
            selectedArchives: res.data,
            searchArchives: res.data,
          });
        }
      });
    }
  };

  getArchiveCategory = async (categoryId: number) => {
    const res = await getCategoryInfo({
      id: categoryId,
    });
    const category = res.data || {};
    if (category.module_id) {
      this.getModule(category.module_id);
    }
  };

  onChangeSelectCategory = (e: any) => {
    let categoryId = 0;
    if (typeof e === 'number') {
      // 单分类
      categoryId = Number(e);
    } else {
      for (let i in e) {
        if (e[i] > 0) {
          categoryId = e[i];
          break;
        }
      }
    }
    setStore('last_category_id', categoryId);
    this.getArchiveCategory(categoryId);
  };

  getModule = async (moduleId: number) => {
    if (this.state.module.id === moduleId) {
      return this.state.module;
    }
    let module = { fields: [] };
    for (const item of this.state.modules) {
      if (item.id === moduleId) {
        module = item;
        break;
      }
    }
    this.setState({
      module: module,
    });
    return module;
  };

  setContent = async (html: string) => {
    this.setState({
      content: html,
    });
  };

  setExtraContent = async (field: string, html: string) => {
    const { extraContent } = this.state;
    extraContent[field] = html;
    this.setState({
      extraContent,
    });
  };

  handleSelectImages = (rows: any) => {
    const { archive } = this.state;
    if (!archive.images) {
      archive.images = [];
    }
    for (const row of rows) {
      let exists = false;
      for (const i in archive.images) {
        if (archive.images[i] === row.file_path) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        archive.images.push(row.file_path);
      }
    }
    this.setState({
      archive,
    });
    message.success(
      this.props.intl.formatMessage({ id: 'setting.system.upload-success' }),
    );
  };

  handleDragStart = (index: number) => {
    this.setState({ dragImageIndex: index });
  };

  handleDragOver = (e: any, index: number) => {
    e.preventDefault();
    const { dragImageIndex, archive } = this.state;
    if (dragImageIndex === -1 || dragImageIndex === index) {
      return;
    }
    const images = [...(archive.images || [])];
    const [moved] = images.splice(dragImageIndex, 1);
    images.splice(index, 0, moved);
    this.setState({
      dragImageIndex: index,
      archive: { ...archive, images },
    });
  };

  handleDragEnd = () => {
    this.setState({ dragImageIndex: -1 });
  };

  handleDrop = (e: any) => {
    e.preventDefault();
    this.handleDragEnd();
  };

  handleMoveImages = (index: number, direction: string, e: any) => {
    e.stopPropagation();
    const { archive } = this.state;
    const images = [...(archive.images || [])];
    if (direction === 'up') {
      if (index <= 0) {
        return;
      }
      const temp = images[index];
      images[index] = images[index - 1];
      images[index - 1] = temp;
    } else {
      if (index >= images.length - 1) {
        return;
      }
      const temp = images[index];
      images[index] = images[index + 1];
      images[index + 1] = temp;
    }
    this.setState({
      archive: { ...archive, images },
    });
  };

  handleCleanLogo = (index: number, e: any) => {
    e.stopPropagation();
    const { archive } = this.state;
    // 请求接口删除
    deleteArchiveImage({ id: archive.id, image_index: index })
      .then(() => {
        archive.logo = '';
        archive.images.splice(index, 1);
        this.setState({
          archive,
        });
      })
      .catch(() => {});
  };

  handleExtractDescription = () => {
    if (this.state.content.length < 100) {
      message.error(
        this.props.intl.formatMessage({
          id: 'content.archive.content.length.error',
        }),
      );
      return false;
    }
    Modal.confirm({
      title: this.props.intl.formatMessage({
        id: 'content.archive.extract.description',
      }),
      content: this.props.intl.formatMessage({
        id: 'content.archive.extract.description.content',
      }),
      onOk: () => {
        anqiExtractDescription({
          text: this.state.content,
        })
          .then((res) => {
            if (res.code === 0) {
              this.formRef?.current?.setFieldsValue({
                description: res.data,
              });
            } else {
              message.info(res.msg);
            }
          })
          .catch((err) => {
            message.error(
              err.msg ||
                this.props.intl.formatMessage({
                  id: 'content.submit.failure',
                }),
            );
          });
      },
    });
  };

  handleExtractKeywords = () => {
    if (this.state.content.length < 100) {
      message.error(
        this.props.intl.formatMessage({
          id: 'content.archive.content.length.error',
        }),
      );
      return false;
    }
    Modal.confirm({
      title: this.props.intl.formatMessage({
        id: 'content.archive.extract.keywords',
      }),
      content: this.props.intl.formatMessage({
        id: 'content.archive.extract.keywords.content',
      }),
      onOk: () => {
        anqiExtractKeywords({
          text: this.state.content,
        })
          .then((res) => {
            if (res.code === 0) {
              this.formRef?.current?.setFieldsValue({
                keywords: res.data?.join(','),
              });
            } else {
              message.info(res.msg);
            }
          })
          .catch((err) => {
            message.error(
              err.msg ||
                this.props.intl.formatMessage({
                  id: 'content.submit.failure',
                }),
            );
          });
      },
    });
  };

  handleChooseKeywords = () => {
    this.setState({
      keywordsVisible: true,
    });
  };

  handleHideKeywords = () => {
    this.setState({
      keywordsVisible: false,
    });
  };

  handleShowArchiveSearchs = () => {
    this.setState({
      archiveSearchVisible: true,
    });
  };

  handleHideArchiveSearchs = () => {
    this.setState({
      archiveSearchVisible: false,
    });
  };

  handleSelectedArchives = async (values: any[]) => {
    const { relations } = this.state;
    for (let i in values) {
      if (!values.hasOwnProperty(i)) continue;
      let exist = false;
      for (let j in relations) {
        if (!relations.hasOwnProperty(j)) continue;
        if (relations[j].id === values[i].id) {
          exist = true;
          break;
        }
      }
      if (!exist) {
        relations.push(values[i]);
      }
    }
    this.setState({
      relations,
    });
    this.handleHideArchiveSearchs();
  };

  handleRemoveRelation = (index: number) => {
    const { relations } = this.state;
    relations.splice(index, 1);
    this.setState({
      relations,
    });
  };

  handleSelectedKeywords = async (values: string[]) => {
    const keywords = (
      this.formRef?.current?.getFieldValue('keywords') || ''
    ).split(',');
    for (const item of values) {
      if (keywords.indexOf(item) === -1) {
        keywords.push(item);
      }
    }
    this.formRef?.current?.setFieldsValue({
      keywords: keywords.join(',').replace(/^,+/, '').replace(/,+$/, ''),
    });
    this.handleHideKeywords();
  };

  onChangeTagInput = (e: any) => {
    const value = e.target?.value || '';
    getTags({
      type: 1,
      title: value,
      pageSize: 10,
    }).then((res) => {
      const data = res.data || [];
      const result: any = {};
      for (const item of data) {
        result[item.title] = item.title;
      }
      this.setState({
        searchedTags: result,
      });
    });
  };

  // silent=true 是 Ctrl+S 自动保存：仍然保存，但不打断用户看 GEO 检查结果。
  onSubmit = async (values: any, silent = false) => {
    if (this.loading) {
      return;
    }
    const {
      archive,
      content,
      extraContent,
      extraTexts,
      extraTimelines,
      relations,
    } = this.state;
    this.loading = true;
    const postData = Object.assign(archive, values);
    postData.relation_ids = relations.map((item: any) => item.id);
    delete postData.relations;
    postData.price = Number((values.price * 100).toFixed(0));
    postData.stock = Number(values.stock);
    // eslint-disable-next-line guard-for-in
    for (let field in extraContent) {
      if (!postData.extra[field]) {
        postData.extra[field] = {};
      }
      postData.extra[field].value = extraContent[field];
    }
    // eslint-disable-next-line guard-for-in
    for (let field in extraTexts) {
      if (!postData.extra[field]) {
        postData.extra[field] = {};
      }
      // 走共享序列化，保留每条目的 type（历史纯文本条目不带 type 字段）
      postData.extra[field].value = serializeFilledTextsItems(extraTexts[field]);
    }
    // eslint-disable-next-line guard-for-in
    for (let field in extraTimelines) {
      if (!postData.extra[field]) {
        postData.extra[field] = {};
      }
      postData.extra[field].value = extraTimelines[field];
    }
    // 必须选择分类
    let categoryIds = [];
    let categoryId = values.category_id;
    if (categoryId === 0) {
      this.loading = false;
      message.error(
        this.props.intl.formatMessage({ id: 'content.category.required' }),
      );
      return;
    }
    // 优先
    categoryIds.push(categoryId);
    if (values.category_ids) {
      for (let i in values.category_ids) {
        if (
          values.category_ids[i] > 0 &&
          values.category_ids[i] !== categoryId
        ) {
          categoryIds.push(values.category_ids[i]);
        }
      }
    }
    postData.category_id = categoryId;
    postData.category_ids = categoryIds;
    // 关联产品分类：nil=不改，0=清空；必须是数值，空串/undefined 统一归 0
    postData.related_category_id = Number(values.related_category_id || 0);
    const hide = message.loading(
      this.props.intl.formatMessage({ id: 'setting.system.submitting' }),
      0,
    );
    postData.content = content;
    if (typeof postData.flag === 'object') {
      postData.flag = postData.flag.join(',');
    }
    const res = await saveArchive(postData);
    this.loading = false;
    hide();
    if (res.code !== 0) {
      if (res.data && res.data.id) {
        // 提示
        Modal.confirm({
          title: res.msg,
          content: this.props.intl.formatMessage({
            id: 'content.submit.confirm',
          }),
          cancelText: this.props.intl.formatMessage({
            id: 'content.submit.cancel',
          }),
          okText: this.props.intl.formatMessage({
            id: 'content.submit.ok-force',
          }),
          onOk: () => {
            values.force_save = true;
            this.onSubmit(values);
          },
        });
        return;
      }
      message.error(res.msg);
    } else {
      // 设置最近更新过的文档
      setStore('latest_update', {
        id: res.data.id,
        timestamp: new Date().getTime() / 1000,
      });
      removeStore('unsaveArchive');
      this.submitted = true;
      const geoWarnings = res.geo_warnings || [];
      if (!silent && geoWarnings.length > 0) {
        // 已经保存成功，这里只是提醒：标题必须写清「已保存」，
        // 否则用户会以为没保存成功而重复提交。
        Modal.warning({
          title: this.props.intl.formatMessage({
            id: 'content.geo.warn.title',
          }),
          width: 640,
          okText: this.props.intl.formatMessage({ id: 'content.geo.warn.ok' }),
          content: (
            <div>
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 12 }}
                message={this.props.intl.formatMessage({
                  id: 'content.geo.warn.hint',
                })}
              />
              {geoWarnings.map((item: any, idx: number) => (
                <div key={idx} style={{ marginBottom: 10 }}>
                  <div style={{ fontWeight: 500 }}>{item.message}</div>
                  <div style={{ color: '#888' }}>{item.suggestion}</div>
                </div>
              ))}
            </div>
          ),
          onOk: () => {
            history.back();
          },
        });
        return;
      }
      message.success(res.msg);
      history.back();
    }
  };

  handleCleanExtraField = (field: string) => {
    const extra: any = {};
    extra[field] = { value: '' };
    this.formRef?.current?.setFieldsValue({ extra });

    const { archive } = this.state;
    delete archive.extra[field];
    this.setState({
      archive,
    });
  };

  handleChangeExtraField = (field: string, value: any) => {
    const extra: any = {};
    extra[field] = { value: value };
    this.formRef?.current?.setFieldsValue({ extra });
    const { archive } = this.state;
    if (!archive.extra[field]) {
      archive.extra[field] = {};
    }
    archive.extra[field].value = value;

    this.setState({
      archive,
    });
  };

  handleUploadExtraField = (field: string, row: any) => {
    const extra: any = {};
    extra[field] = { value: row.file_path };
    this.formRef?.current?.setFieldsValue({ extra });
    const { archive } = this.state;
    if (!archive.extra[field]) {
      archive.extra[field] = {};
    }
    archive.extra[field].value = row.file_path;

    this.setState({
      archive,
    });
  };

  handleCleanExtraFieldItem = (field: string, index: number) => {
    const { archive } = this.state;
    archive.extra[field].value?.splice(index, 1);
    const extra: any = {};
    extra[field] = { value: archive.extra[field].value };
    this.formRef?.current?.setFieldsValue({ extra });

    this.setState({
      archive,
    });
  };

  handleMoveExtraFieldItem = (
    field: string,
    index: number,
    direction: 'up' | 'down',
  ) => {
    const { archive } = this.state;
    if (direction === 'up') {
      if (index <= 0) {
        return;
      }
      const temp = archive.extra[field].value[index];
      archive.extra[field].value[index] = archive.extra[field].value[index - 1];
      archive.extra[field].value[index - 1] = temp;
    } else {
      if (index >= archive.extra[field].value.length - 1) {
        return;
      }
      const temp = archive.extra[field].value[index];
      archive.extra[field].value[index] = archive.extra[field].value[index + 1];
      archive.extra[field].value[index + 1] = temp;
    }
    this.setState({
      archive,
    });
  };

  handleUploadExtraFieldItem = (field: string, rows: any) => {
    const { archive } = this.state;
    if (!archive.extra[field]) {
      archive.extra[field] = {
        value: [],
      };
    }
    if (!archive.extra[field].value?.length) {
      archive.extra[field].value = [];
    }
    for (const row of rows) {
      let exists = false;
      for (const i in archive.extra[field].value) {
        if (archive.extra[field].value[i] === row.file_path) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        archive.extra[field].value.push(row.file_path);
      }
    }
    const extra: any = {};
    extra[field] = { value: archive.extra[field].value };
    this.formRef?.current?.setFieldsValue({ extra });

    this.setState({
      archive,
    });
  };

  // texts 字段的统一入口：子组件回传序列化后的条目数组，这里同时写 state 与表单，
  // 提交时 postData.extra[field].value 用的是 state 里的这份。
  onChangeExtraTexts = (field: string, list: any[]) => {
    const extraTexts = { ...this.state.extraTexts, [field]: list };
    const extra: any = {};
    extra[field] = { value: list };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({ extraTexts });
  };

  //////////
  onChangeExtraTimelineField = (field: string, keyName: any, value: any) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field]) {
      extraTimelines[field] = {
        title: '',
        content: '',
        status: '',
        images: [],
        extra: {},
        items: [],
      };
    }
    extraTimelines[field][keyName] = value;

    const extra: any = {};
    extra[field] = { value: { idx: { keyName: value } } };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  onChangeExtraTimelineExtra = (
    field: string,
    extraKey: string,
    extraValue: any,
  ) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field].extra) {
      extraTimelines[field].extra = {};
    }
    extraTimelines[field].extra[extraKey] = extraValue;
    const extra: any = {};
    extra[field] = {
      value: { extra: extraTimelines[field].extra },
    };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  handleUploadExtraTimelineImage = (field: string, rows: any) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field].images) {
      extraTimelines[field].images = [];
    }
    for (const row of rows) {
      let exists = false;
      for (const i in extraTimelines[field].images) {
        if (extraTimelines[field].images[i] === row.file_path) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        extraTimelines[field].images.push(row.file_path);
      }
    }
    const extra: any = {};
    extra[field] = { value: { images: extraTimelines[field].images } };
    this.formRef?.current?.setFieldsValue({ extra });

    this.setState({
      extraTimelines,
    });
  };

  onAddExtraTimelineItem = (field: string) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field].items) {
      extraTimelines[field].items = [];
    }
    extraTimelines[field].items.push({
      title: '',
      content: '',
      status: '',
      images: [],
      extra: {},
      items: [],
    });

    const extra: any = {};
    extra[field] = {
      value: { items: extraTimelines[field].items },
    };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  onChangeExtraTimelineItemField = (
    field: string,
    idx: number,
    keyName: any,
    value: any,
  ) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field].items[idx]) {
      extraTimelines[field].items[idx] = {
        title: '',
        content: '',
        status: '',
        images: [],
        extra: {},
        items: [],
      };
    }
    extraTimelines[field].items[idx][keyName] = value;

    const extra: any = {};
    extra[field] = {
      value: { items: extraTimelines[field].items },
    };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  onChangeExtraTimelineItemExtra = (
    field: string,
    idx: number,
    extraKey: string,
    extraValue: any,
  ) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field].items[idx].extra) {
      extraTimelines[field].items[idx].extra = {};
    }
    extraTimelines[field].items[idx].extra[extraKey] = extraValue;

    const extra: any = {};
    extra[field] = {
      value: { items: extraTimelines[field].items },
    };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  handleUploadExtraTimelineItemImage = (
    field: string,
    idx: number,
    rows: any,
  ) => {
    const { extraTimelines } = this.state;
    if (!extraTimelines[field].items[idx].images) {
      extraTimelines[field].items[idx].images = [];
    }
    for (const row of rows) {
      let exists = false;
      for (const i in extraTimelines[field].items[idx].images) {
        if (extraTimelines[field].items[idx].images[i] === row.file_path) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        extraTimelines[field].items[idx].images.push(row.file_path);
      }
    }
    const extra: any = {};
    extra[field] = {
      value: { items: extraTimelines[field].items },
    };
    this.formRef?.current?.setFieldsValue({ extra });

    this.setState({
      extraTimelines,
    });
  };

  onMoveUpExtraTimelineItem = (field: string, idx: number) => {
    const { extraTimelines } = this.state;
    // 移动
    if (idx > 0) {
      const tmp = extraTimelines[field].items[idx];
      extraTimelines[field].items[idx] = extraTimelines[field].items[idx - 1];
      extraTimelines[field].items[idx - 1] = tmp;
      const extra: any = {};
      extra[field] = { value: { items: extraTimelines[field].items } };
      this.formRef?.current?.setFieldsValue({ extra });
      this.setState({
        extraTimelines,
      });
    }
  };

  onMoveDownExtraTimelineItem = (field: string, idx: number) => {
    const { extraTimelines } = this.state;
    // 移动
    if (idx < extraTimelines[field].items.length - 1) {
      const tmp = extraTimelines[field].items[idx];
      extraTimelines[field].items[idx] = extraTimelines[field].items[idx + 1];
      extraTimelines[field].items[idx + 1] = tmp;
      const extra: any = {};
      extra[field] = { value: { items: extraTimelines[field].items } };
      this.formRef?.current?.setFieldsValue({ extra });
      this.setState({
        extraTimelines,
      });
    }
  };

  onRemoveExtraTimelineItem = (field: string, idx: number) => {
    const { extraTimelines } = this.state;
    Modal.confirm({
      title: this.props.intl.formatMessage({
        id: 'content.module.field.delete.confirm',
      }),
      content: this.props.intl.formatMessage({
        id: 'content.module.field.delete.content',
      }),
      onOk: () => {
        if (extraTimelines[field].items.length === 1) {
          extraTimelines[field] = [];
        } else {
          extraTimelines[field].items.splice(idx, 1);
        }
        const extra: any = {};
        extra[field] = { value: { items: extraTimelines[field].items } };
        this.formRef?.current?.setFieldsValue({ extra });
        this.setState({
          extraTimelines,
        });
      },
    });
  };

  onRemoveExtraTimelineImage = (field: string, imageIdx: number) => {
    const { extraTimelines } = this.state;
    if (extraTimelines[field].images.length <= 1) {
      extraTimelines[field] = [];
    } else {
      extraTimelines[field].images.splice(imageIdx, 1);
    }
    const extra: any = {};
    extra[field] = { value: { images: extraTimelines[field].images } };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  onRemoveExtraTimelineItemImage = (
    field: string,
    idx: number,
    imageIdx: number,
  ) => {
    const { extraTimelines } = this.state;
    if (extraTimelines[field].items[idx].images.length <= 1) {
      extraTimelines[field] = [];
    } else {
      extraTimelines[field].items[idx].images.splice(imageIdx, 1);
    }
    const extra: any = {};
    extra[field] = { value: { items: extraTimelines[field].items } };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  onReduceExtraTimelineExtra = (field: string, extraKey: string) => {
    const { extraTimelines } = this.state;
    if (extraTimelines[field].extra.length < 1) {
      return;
    }
    delete extraTimelines[field].extra[extraKey];
    const extra: any = {};
    extra[field] = { value: { extra: extraTimelines[field].extra } };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  onReduceExtraTimelineItemExtra = (
    field: string,
    idx: number,
    extraKey: string,
  ) => {
    const { extraTimelines } = this.state;
    if (extraTimelines[field].items[idx].extra.length < 1) {
      return;
    }
    delete extraTimelines[field].items[idx].extra[extraKey];
    const extra: any = {};
    extra[field] = { value: { items: extraTimelines[field].items } };
    this.formRef?.current?.setFieldsValue({ extra });
    this.setState({
      extraTimelines,
    });
  };

  handleAddTimelineExtra = (field: string) => {
    this.setState({
      timelineField: field,
      timelineExtraVisible: true,
      timelineItemIndex: -1,
    });
  };

  handleAddTimelineItemExtra = (field: string, idx: number) => {
    this.setState({
      timelineField: field,
      timelineExtraVisible: true,
      timelineItemIndex: idx,
    });
  };
  //////////

  handleKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === 's' && (event.ctrlKey || event.metaKey)) {
      const values = this.formRef.current?.getFieldsFormatValue?.();
      // 自动保存：不弹 GEO 检查结果，否则每次 Ctrl+S 都要点掉一个弹窗。
      this.onSubmit(values, true);

      event.preventDefault();
    }
  };

  aiGenerateArticle = () => {
    const values = this.formRef.current?.getFieldsFormatValue?.() || {};
    this.setState({
      aiTitle: values.title,
      aiVisible: true,
    });
  };

  onHideAiGenerate = () => {
    this.setState({
      aiVisible: false,
    });
  };

  aiTdkGenerate = () => {
    this.setState({
      aiTdkVisible: true,
    });
  };

  onHideAiTdkVisible = () => {
    this.setState({
      aiTdkVisible: false,
    });
  };

  onFinishAiGenerate = async (values: any) => {
    this.onHideAiGenerate();
    this.formRef.current?.setFieldsValue({ title: values.title });
    //
    let content = values.content.trim();

    this.setContent(content);
    this.editorRef.current?.setInnerContent(content);
  };

  onFinishAiTdk = async (values: any) => {
    this.onHideAiTdkVisible();
    let data: any = {};
    if (values.title?.length > 0) {
      data.title = values.title;
    }
    if (values.keywords?.length > 0) {
      data.keywords = values.keywords;
    }
    if (values.description?.length > 0) {
      data.description = values.description;
    }
    this.formRef.current?.setFieldsValue(data);
  };

  // ---- AI 补结构 ----
  // 生成结果只放进本组件的 state：用户勾选「我已核对」后才插入正文，
  // 插入也只是改编辑器内容，仍然要再点保存才会落库。
  geoAiTitleId = () => {
    switch (this.state.geoAiKind) {
      case 'answer_block':
        return 'content.geo.ai.answer';
      case 'key_points':
        return 'content.geo.ai.points';
      case 'faq':
        return 'content.geo.ai.faq';
      case 'sources':
        return 'content.geo.ai.sources';
      default:
        return 'content.geo.ai.title';
    }
  };

  // FAQPage 结构化数据只从 schema_role=faq 的 texts 字段生成（后端 jsonLdFaqItems）。
  // 模型没配这个字段时无法产出 FAQPage，FAQ 生成会降级为插入正文。
  geoAiFaqField = (): any | null => {
    const { module } = this.state;
    const fields = module?.fields || [];
    return (
      fields.find(
        (field: any) =>
          field.type === 'texts' && field.schema_role === 'faq',
      ) || null
    );
  };

  // 要点字段与 FAQ 同构：识别按「类型 + 角色」，不硬匹配字段名。
  geoAiPointsField = (): any | null => {
    const { module } = this.state;
    const fields = module?.fields || [];
    return (
      fields.find(
        (field: any) =>
          field.type === 'texts' && field.schema_role === 'points',
      ) || null
    );
  };

  // 有对应字段时按钮是「写入 XX 字段」，否则降级插正文。
  geoAiOkTextId = () => {
    if (this.state.geoAiKind === 'faq' && this.geoAiFaqField()) {
      return 'content.geo.ai.insert.field';
    }
    if (this.state.geoAiKind === 'key_points' && this.geoAiPointsField()) {
      return 'content.geo.ai.insert.field.points';
    }
    return 'content.geo.ai.insert';
  };

  // 跳到模型设置，定位到字段配置；用户加好 schema_role=faq 的 texts 字段后
  // 回到文章页重新生成即可产出 FAQPage。
  goGeoAiFaqConfig = () => {
    history.push('/archive/module');
  };

  // 读取表单里未保存的当前摘要（description），拿不到时回退已加载的存档值。
  getGeoAiCurrentDescription = (): string => {
    return (
      this.formRef.current?.getFieldValue('description') ||
      this.formRef.current?.getFieldsFormatValue?.()?.description ||
      this.state.archive?.description ||
      ''
    );
  };

  // 答案块转摘要纯文本：去 Markdown/HTML 标记与多余空白，按码点截断到 1000，
  // 与数据库 varchar(1000) 对齐。
  geoAiAnswerToDescription = (text: string): string => {
    let t = (text || '')
      .replace(/```[\s\S]*?```/g, ' ') // 代码块
      .replace(/`([^`]*)`/g, '$1') // 行内代码
      .replace(/!\[[^\]]*\]\([^)]*\)/g, '') // 图片
      .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1') // 链接保留文字
      .replace(/^#{1,6}\s+/gm, '') // 标题
      .replace(/^>\s?/gm, '') // 引用
      .replace(/^[-*+]\s+/gm, '') // 无序列表符号
      .replace(/^\s*\d+\.\s+/gm, '') // 有序列表符号
      .replace(/\*\*([^*]+)\*\*/g, '$1') // 粗体
      .replace(/__([^_]+)__/g, '$1')
      .replace(/\*([^*]+)\*/g, '$1') // 斜体
      .replace(/~~([^~]+)~~/g, '$1')
      .replace(/<[^>]+>/g, ' '); // HTML 标签
    t = t
      .replace(/[ \t]+/g, ' ')
      .replace(/\s*\n\s*/g, '\n')
      .replace(/\n{2,}/g, '\n')
      .trim();
    const chars = Array.from(t);
    if (chars.length > 1000) {
      t = chars.slice(0, 1000).join('');
    }
    return t;
  };

  // 要点优先取后端结构化 items 的 text；items 为空时回退解析 text 行。
  extractGeoPoints = (result: any): string[] => {
    const items = (result?.items || [])
      .map((item: any) => (item.text || '').trim())
      .filter(Boolean);
    if (items.length > 0) {
      return items;
    }
    return (result?.text || '')
      .split(/\r?\n/)
      .map((line: string) => line.replace(/^\s*[-*+]\s+/, '').trim())
      .filter(Boolean);
  };

  openGeoAi = (kind: string) => {
    this.setState({
      geoAiVisible: true,
      geoAiKind: kind,
      geoAiResult: null,
      geoAiChecked: false,
      // 每次打开按当前摘要重置：默认保留现有摘要，不预选替换。
      geoAiAnswerReplace: false,
    });
    this.generateGeoAi(kind);
  };

  generateGeoAi = async (kind: string) => {
    const values = this.formRef.current?.getFieldsFormatValue?.() || {};
    this.setState({ geoAiLoading: true });
    const res = await pluginGeoAi({
      kind,
      title: values.title || this.state.archive.title || '',
      content: this.state.content,
    });
    this.setState({ geoAiLoading: false });
    if (res.code !== 0) {
      message.error(res.msg);
      this.setState({ geoAiVisible: false });
      return;
    }
    this.setState({ geoAiResult: res.data });
  };

  onChangeGeoAiText = (e: any) => {
    const { geoAiResult } = this.state;
    this.setState({
      geoAiResult: { ...geoAiResult, text: e.target.value },
    });
  };

  // FAQ 的场景所见即所得：用户核的就是写入 faq 字段的问答对本身。
  onChangeGeoAiFaqItem = (idx: number, field: string, value: string) => {
    const { geoAiResult } = this.state;
    const items = [...(geoAiResult?.items || [])];
    if (!items[idx]) {
      return;
    }
    items[idx] = { ...items[idx], [field]: value };
    this.setState({ geoAiResult: { ...geoAiResult, items } });
  };

  insertGeoAi = () => {
    const {
      geoAiKind,
      geoAiResult,
      geoAiChecked,
      content,
      contentSetting,
      geoAiAnswerReplace,
    } = this.state;
    if (!geoAiResult || !geoAiChecked) {
      return;
    }

    // FAQ 优先写 schema_role=faq 的 texts 字段：正文里的问答不会产出
    // FAQPage 结构化数据，写进字段才能让 AI 引擎读到。没有该字段时才降级插正文。
    if (geoAiKind === 'faq') {
      const faqField = this.geoAiFaqField();
      if (faqField) {
        const items = (geoAiResult.items || [])
          .map((item: any) => {
            // texts 条目：key=问题、value=答案、type 留空表示历史纯文本格式；
            // 与后端 jsonLdFaqItems 的「key=问题、value=答案」约定一致。
            // 多值序列化以 values 为真相，value 与 values 必须同时填充。
            const answer = (item.answer || '').trim();
            return {
              key: (item.question || '').trim(),
              value: (item.answer || '').trim(),
              values: answer ? [answer] : ([] as string[]),
              type: '' as const,
            };
          })
          .filter((item: any) => item.key && item.value);
        if (items.length === 0) {
          message.error(
            this.props.intl.formatMessage({ id: 'content.geo.ai.empty' }),
          );
          return;
        }
        // 追加到已有问答后面，不覆盖人工已填的条目。
        const existing = this.state.extraTexts?.[faqField.field_name] || [];
        this.onChangeExtraTexts(faqField.field_name, [...existing, ...items]);
        this.setState({ geoAiVisible: false });
        message.success(
          this.props.intl.formatMessage({ id: 'content.geo.ai.faq.field' }),
        );
        return;
      }
    }

    // 要点优先写 schema_role=points 的 texts 字段；没有该字段时降级追加正文末尾。
    if (geoAiKind === 'key_points') {
      const pointsField = this.geoAiPointsField();
      if (pointsField) {
        const points = this.extractGeoPoints(geoAiResult);
        if (points.length === 0) {
          message.error(
            this.props.intl.formatMessage({ id: 'content.geo.ai.empty' }),
          );
          return;
        }
        const items = points.map((point: string) => ({
          key: '',
          value: point,
          values: [point],
          type: '' as const,
        }));
        const existing = this.state.extraTexts?.[pointsField.field_name] || [];
        this.onChangeExtraTexts(pointsField.field_name, [...existing, ...items]);
        this.setState({ geoAiVisible: false });
        message.success(
          this.props.intl.formatMessage({ id: 'content.geo.ai.points.field' }),
        );
        return;
      }
    }

    // Markdown 编辑器插 Markdown 原文；富文本/简洁编辑器插后端渲染好的 HTML。
    // FAQ 降级插正文时用编辑后的 items 现构造 block，避免「改了问答但插进去还是旧的」。
    const isMarkdown = contentSetting.editor === 'markdown';
    let block = (isMarkdown ? geoAiResult.text : geoAiResult.html) || '';
    if (geoAiKind === 'faq') {
      const pairs = (geoAiResult.items || []).filter(
        (item: any) => (item.question || '').trim() && (item.answer || '').trim(),
      );
      block = isMarkdown
        ? pairs
            .map(
              (item: any) =>
                `Q: ${item.question.trim()}\nA: ${item.answer.trim()}`,
            )
            .join('\n\n')
        : pairs
            .map(
              (item: any) =>
                `<p><strong>Q: ${item.question.trim()}</strong></p>` +
                `<p>A: ${item.answer.trim()}</p>`,
            )
            .join('');
    }
    if (!block.trim()) {
      message.error(
        this.props.intl.formatMessage({ id: 'content.geo.ai.empty' }),
      );
      return;
    }

    // answer_block：前插正文开头，同时按冲突策略更新摘要 description。
    // 摘要为空才直接写入；已有摘要时默认保留，只有用户显式选择替换才覆盖，不自动拼接。
    if (geoAiKind === 'answer_block') {
      const desc = this.geoAiAnswerToDescription(
        isMarkdown ? geoAiResult.text : geoAiResult.html,
      );
      const currentDesc = this.getGeoAiCurrentDescription();
      if (desc && (!currentDesc || geoAiAnswerReplace)) {
        this.formRef.current?.setFieldsValue({ description: desc });
      }
    }

    const sep = content.trim() ? '\n\n' : '';
    // sources 显式走正文末尾追加；answer_block 前插正文开头；其余（含降级的
    // FAQ/要点）一律追加末尾，避免被 answer_block 的前插逻辑误伤。
    const next =
      geoAiKind === 'answer_block'
        ? `${block}${sep}${content}`
        : `${content}${sep}${block}`;
    this.setContent(next);
    this.editorRef.current?.setInnerContent(next);
    this.setState({ geoAiVisible: false });
    message.success(
      this.props.intl.formatMessage({ id: 'content.geo.ai.inserted' }),
    );
  };

  onSearchArchives = (e: any) => {
    getArchives({ title: e, pageSize: 10 }).then((res) => {
      // 如果是已经有选择的 ParentId,则把它加入到开头
      const searchItems: any[] = [];
      if (this.state.selectedArchives) {
        searchItems.push(...this.state.selectedArchives);
      } else {
        searchItems.push({
          id: 0,
          title: this.props.intl.formatMessage({
            id: 'content.parent_id.empty',
          }),
        });
      }
      this.setState({
        searchArchives: searchItems.concat(res.data || []),
      });
    });
  };

  onSearchUsers = (e: any) => {
    pluginGetUsers({ q: e, pageSize: 10 }).then((res) => {
      // 如果是已经有选择的 ParentId,则把它加入到开头
      const searchItems: any[] = [];
      if (this.state.selectedUser.id) {
        searchItems.push(this.state.selectedUser);
      } else {
        searchItems.push({
          id: 0,
          title: this.props.intl.formatMessage({
            id: 'content.parent_id.empty',
          }),
        });
      }
      this.setState({
        searchUsers: searchItems.concat(res.data || []),
      });
    });
  };

  // 城市选择远程搜索：分站数量多时不能一次性拉全量，按页 + 关键词查询。
  loadPlaces = async (keyword = '') => {
    const seq = ++this.placeRequestSeq;
    this.setState({ placeLoading: true });
    try {
      const res = await getPlaces(buildPlaceSearchParams(keyword));
      if (seq !== this.placeRequestSeq) {
        return;
      }
      const list = mergeSelectedPlace(res.data || [], this.state.placeSelected);
      this.setState({ places: list, placeLoading: false });
    } catch (e) {
      if (seq === this.placeRequestSeq) {
        this.setState({ placeLoading: false });
      }
    }
  };

  loadSelectedPlace = async (placeId: number) => {
    if (!placeId || placeId <= 0) {
      this.setState({ placeSelected: null });
      return;
    }
    try {
      const res = await getPlaces(buildPlaceLookupParams(placeId));
      const place = Array.isArray(res.data) ? res.data[0] : null;
      if (!place) {
        return;
      }
      this.setState({
        placeSelected: place,
        places: mergeSelectedPlace(this.state.places || [], place),
      });
    } catch (e) {
      // 回显失败不影响表单提交，下拉里仍可重新搜索选择。
    }
  };

  handlePlaceSearch = (value: string) => {
    if (this.placeSearchTimer) {
      clearTimeout(this.placeSearchTimer);
    }
    this.placeSearchTimer = setTimeout(() => {
      this.placeSearchTimer = null;
      this.loadPlaces(value);
    }, 300);
  };

  handlePlaceChange = (value: any) => {
    const id = Number(value || 0);
    if (!id) {
      this.setState({ placeSelected: null });
      return;
    }
    const found = (this.state.places || []).find((item: any) => item.id === id);
    if (found) {
      this.setState({ placeSelected: found });
    }
  };

  render() {
    const {
      archive,
      content,
      extraContent,
      extraTexts,
      extraTimelines,
      module,
      fetched,
      keywordsVisible,
      searchedTags,
      aiTitle,
      aiVisible,
      aiTdkVisible,
      contentSetting,
      archiveSearchVisible,
      timelineExtraVisible,
      timelineField,
      timelineItemIndex,
      relations,
      searchArchives,
      searchUsers,
      categories,
      placeSetting,
      places,
      placeLoading,
      geoAiVisible,
      geoAiLoading,
      geoAiResult,
      geoAiChecked,
      geoAiKind,
      geoAiAnswerReplace,
      newKey,
    } = this.state;
    return (
      <NewContainer
        title={
          <div className="heading-title">
            {archive.id > 0 ? (
              <div>
                {archive.title}{' '}
                {archive.status === 1 ? (
                  <Badge
                    className="site-badge-count-109"
                    count={this.props.intl.formatMessage({
                      id: 'content.status.normal',
                    })}
                    style={{ backgroundColor: '#52c41a' }}
                  />
                ) : (
                  <Badge
                    className="site-badge-count-109"
                    count={this.props.intl.formatMessage({
                      id: 'content.status.draft',
                    })}
                    style={{ backgroundColor: '#999999' }}
                  />
                )}
              </div>
            ) : (
              <FormattedMessage id="content.archive.add" />
            )}
          </div>
        }
        extra={
          archive.id > 0 ? (
            <Space size={8}>
              <Button
                onClick={() => {
                  history.push('/archive/detail?copyid=' + archive.id);
                }}
              >
                <FormattedMessage id="content.action.copy" />
              </Button>
              <Button
                onClick={() => {
                  window.open(archive.link);
                }}
              >
                <FormattedMessage id="menu.preview" />
              </Button>
              <Dropdown
                menu={{
                  items: [
                    {
                      key: 'delete',
                      label: this.props.intl.formatMessage({
                        id: 'setting.system.delete',
                      }),
                      onClick: () => {
                        this.handleRemove(archive.id);
                      },
                    },
                  ],
                }}
                key="more"
              >
                <Button>
                  <FormattedMessage id="content.action.more" />
                  <MoreOutlined />
                </Button>
              </Dropdown>
            </Space>
          ) : null
        }
        onTabChange={(key) => this.onTabChange(key)}
      >
        <Card key={newKey} onKeyDown={this.handleKeyDown}>
          {fetched && (
            <ProForm
              initialValues={archive}
              layout="horizontal"
              formRef={this.formRef}
              onFinish={this.onSubmit}
            >
              <Row gutter={20}>
                <Col sm={18} xs={24}>
                  <ProFormText
                    name="title"
                    label={this.props.intl.formatMessage({
                      id: 'content.title.name',
                    })}
                  />
                  <ProFormCheckbox.Group
                    name="flag"
                    label={this.props.intl.formatMessage({
                      id: 'content.flag.name',
                    })}
                    valueEnum={{
                      h: this.props.intl.formatMessage({
                        id: 'content.flag.h',
                      }),
                      c: this.props.intl.formatMessage({
                        id: 'content.flag.c',
                      }),
                      f: this.props.intl.formatMessage({
                        id: 'content.flag.f',
                      }),
                      a: this.props.intl.formatMessage({
                        id: 'content.flag.a',
                      }),
                      s: this.props.intl.formatMessage({
                        id: 'content.flag.s',
                      }),
                      b: this.props.intl.formatMessage({
                        id: 'content.flag.b',
                      }),
                      p: this.props.intl.formatMessage({
                        id: 'content.flag.p',
                      }),
                      j: this.props.intl.formatMessage({
                        id: 'content.flag.j',
                      }),
                    }}
                  />
                  <ProFormText
                    name="keywords"
                    label={this.props.intl.formatMessage({
                      id: 'content.keywords.name',
                    })}
                    fieldProps={{
                      suffix: (
                        <Space size={16}>
                          <span
                            className="link"
                            onClick={this.handleExtractKeywords}
                          >
                            <FormattedMessage id="content.keywords.extract" />
                          </span>
                          <span
                            className="link"
                            onClick={this.handleChooseKeywords}
                          >
                            <FormattedMessage id="content.keywords.select" />
                          </span>
                        </Space>
                      ),
                    }}
                  />
                  <ProFormTextArea
                    name="description"
                    label={this.props.intl.formatMessage({
                      id: 'content.description.name',
                    })}
                    extra={
                      <div className="mt-small">
                        <Space size={20}>
                          <span
                            className="link extract-tag"
                            onClick={this.aiTdkGenerate}
                          >
                            <FormattedMessage id="component.aitdk.btn.generate" />
                          </span>
                          <span
                            className="link extract-tag"
                            onClick={this.handleExtractDescription}
                          >
                            <FormattedMessage id="content.description.extract" />
                          </span>
                        </Space>
                      </div>
                    }
                  />

                  <CollapseItem
                    header={this.props.intl.formatMessage({
                      id: 'content.param.other',
                    })}
                    showArrow
                    key="1"
                  >
                    <Row gutter={20}>
                      <Col sm={12} xs={24}>
                        <ProFormText
                          label={this.props.intl.formatMessage({
                            id: 'content.origin-url.name',
                          })}
                          name="origin_url"
                          placeholder={this.props.intl.formatMessage({
                            id: 'content.field.default',
                          })}
                          extra={this.props.intl.formatMessage({
                            id: 'content.origin-url.description',
                          })}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormText
                          name="seo_title"
                          label={this.props.intl.formatMessage({
                            id: 'content.seo-title.name',
                          })}
                          placeholder={this.props.intl.formatMessage({
                            id: 'content.seo-title.placeholder',
                          })}
                          extra={
                            <div>
                              {this.props.intl.formatMessage({
                                id: 'content.seo-title.description',
                              })}
                              {', '}
                              <FormattedMessage id="setting.index.title.tips" />
                              <Popover
                                content={
                                  <div style={{ whiteSpace: 'pre-wrap' }}>
                                    {this.props.intl.formatMessage({
                                      id: 'setting.index.params.tips',
                                    })}
                                  </div>
                                }
                                title={this.props.intl.formatMessage({
                                  id: 'setting.index.title.tips',
                                })}
                              >
                                {' '}
                                <QuestionCircleOutlined />
                              </Popover>
                            </div>
                          }
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormText
                          name="canonical_url"
                          label={this.props.intl.formatMessage({
                            id: 'content.canonical-url.name',
                          })}
                          placeholder={this.props.intl.formatMessage({
                            id: 'content.canonical-url.placeholder',
                          })}
                          extra={this.props.intl.formatMessage({
                            id: 'content.canonical-url.description',
                          })}
                        />
                      </Col>
                      <Col sm={24} xs={24}>
                        <ProFormTextArea
                          name="json_ld"
                          label={this.props.intl.formatMessage({
                            id: 'content.json-ld.name',
                          })}
                          placeholder={this.props.intl.formatMessage({
                            id: 'content.json-ld.placeholder',
                          })}
                          fieldProps={{ rows: 6 }}
                          extra={this.props.intl.formatMessage({
                            id: 'content.json-ld.description',
                          })}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormText
                          name="fixed_link"
                          label={this.props.intl.formatMessage({
                            id: 'content.fixed-link.name',
                          })}
                          placeholder={this.props.intl.formatMessage({
                            id: 'content.canonical-url.placeholder',
                          })}
                          extra={this.props.intl.formatMessage({
                            id: 'content.fixed-link.description',
                          })}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormSelect
                          label={this.props.intl.formatMessage({
                            id: 'content.archive-template.name',
                          })}
                          showSearch
                          name="template"
                          request={async () => {
                            const res = await getDesignTemplateFiles({});
                            const data = [
                              {
                                path: '',
                                remark: this.props.intl.formatMessage({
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
                          extra={this.props.intl.formatMessage({
                            id: 'content.archive-template.description',
                          })}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormDigit
                          label={this.props.intl.formatMessage({
                            id: 'content.price.name',
                          })}
                          name="price"
                          fieldProps={{
                            precision: 0,
                            addonAfter: this.props.intl.formatMessage({
                              id: 'content.price.suffix',
                            }),
                          }}
                          extra={this.props.intl.formatMessage({
                            id: 'content.papriceram.description',
                          })}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormDigit
                          label={this.props.intl.formatMessage({
                            id: 'content.stock.name',
                          })}
                          name="stock"
                          fieldProps={{
                            precision: 0,
                            addonAfter: this.props.intl.formatMessage({
                              id: 'content.stock.suffix',
                            }),
                          }}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormSelect
                          name="read_level"
                          label={this.props.intl.formatMessage({
                            id: 'content.read-level.name',
                          })}
                          request={async () => {
                            const res = await pluginGetUserGroups({});
                            return [
                              {
                                level: 0,
                                title: this.props.intl.formatMessage({
                                  id: 'content.unlimit',
                                }),
                                id: 0,
                              },
                            ].concat(res.data || []);
                          }}
                          fieldProps={{
                            fieldNames: {
                              label: 'title',
                              value: 'level',
                            },
                            optionItemRender(item: any) {
                              return (
                                <div
                                  dangerouslySetInnerHTML={{
                                    __html: 'L' + item.level + item.title,
                                  }}
                                ></div>
                              );
                            },
                          }}
                          extra={this.props.intl.formatMessage({
                            id: 'content.read-level.description',
                          })}
                        />
                      </Col>
                      <Col sm={12} xs={24}>
                        <ProFormText
                          name="password"
                          label={this.props.intl.formatMessage({
                            id: 'content.password.name',
                          })}
                          placeholder={this.props.intl.formatMessage({
                            id: 'content.password.placeholder',
                          })}
                          extra={this.props.intl.formatMessage({
                            id: 'content.password.description',
                          })}
                        />
                      </Col>
                    </Row>
                  </CollapseItem>
                  {module.fields && (
                    <CollapseItem
                      header={this.props.intl.formatMessage({
                        id: 'content.param.extra-fields',
                      })}
                      open
                      showArrow
                      key="2"
                    >
                      <Row gutter={20}>
                        {module.fields?.map(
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
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    required={item.required ? true : false}
                                    placeholder={
                                      item.content &&
                                      this.props.intl.formatMessage({
                                        id: 'content.param.default',
                                      }) + item.content
                                    }
                                  />
                                ) : item.type === 'number' ? (
                                  <ProFormDigit
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    required={item.required ? true : false}
                                    placeholder={
                                      item.content &&
                                      this.props.intl.formatMessage({
                                        id: 'content.param.default',
                                      }) + item.content
                                    }
                                  />
                                ) : item.type === 'textarea' ? (
                                  <ProFormTextArea
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    required={item.required ? true : false}
                                    placeholder={
                                      item.content &&
                                      this.props.intl.formatMessage({
                                        id: 'content.param.default',
                                      }) + item.content
                                    }
                                  />
                                ) : item.type === 'editor' ? (
                                  ''
                                ) : item.type === 'radio' ? (
                                  <ProFormRadio.Group
                                    name={['extra', item.field_name, 'value']}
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
                                    name={['extra', item.field_name, 'value']}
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
                                    name={['extra', item.field_name, 'value']}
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
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                  >
                                    {archive.extra?.[item.field_name]?.value ? (
                                      <div className="ant-upload-item">
                                        <ImageItem
                                          src={
                                            archive.extra?.[item.field_name]
                                              ?.value
                                          }
                                          size={100}
                                        />
                                        <span
                                          className="delete"
                                          onClick={this.handleCleanExtraField.bind(
                                            this,
                                            item.field_name,
                                          )}
                                        >
                                          <DeleteOutlined />
                                        </span>
                                      </div>
                                    ) : (
                                      <AttachmentSelect
                                        onSelect={this.handleUploadExtraField.bind(
                                          this,
                                          item.field_name,
                                        )}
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
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                  >
                                    {archive.extra?.[item.field_name]?.value
                                      ?.length
                                      ? archive.extra[
                                          item.field_name
                                        ].value.map(
                                          (inner: string, idx: number) => (
                                            <div
                                              className="ant-upload-item"
                                              key={idx}
                                            >
                                              <ImageItem
                                                src={inner}
                                                size={100}
                                              />
                                              <div className="ant-upload-item-action">
                                                <Tag
                                                  onClick={this.handleMoveExtraFieldItem.bind(
                                                    this,
                                                    item.field_name,
                                                    idx,
                                                    'up',
                                                  )}
                                                >
                                                  <LeftOutlined />
                                                </Tag>
                                                <Tag
                                                  color="red"
                                                  onClick={this.handleCleanExtraFieldItem.bind(
                                                    this,
                                                    item.field_name,
                                                    idx,
                                                  )}
                                                >
                                                  <DeleteOutlined />
                                                </Tag>
                                                <Tag
                                                  onClick={this.handleMoveExtraFieldItem.bind(
                                                    this,
                                                    item.field_name,
                                                    idx,
                                                    'down',
                                                  )}
                                                >
                                                  <RightOutlined />
                                                </Tag>
                                              </div>
                                            </div>
                                          ),
                                        )
                                      : null}
                                    <AttachmentSelect
                                      onSelect={this.handleUploadExtraFieldItem.bind(
                                        this,
                                        item.field_name,
                                      )}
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
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                  >
                                    {archive.extra?.[item.field_name]?.value ? (
                                      <div className="ant-upload-item ant-upload-file">
                                        <span>
                                          {
                                            archive.extra?.[item.field_name]
                                              ?.value
                                          }
                                        </span>
                                        <span
                                          className="delete"
                                          onClick={this.handleCleanExtraField.bind(
                                            this,
                                            item.field_name,
                                          )}
                                        >
                                          <DeleteOutlined />
                                        </span>
                                      </div>
                                    ) : (
                                      <AttachmentSelect
                                        onSelect={this.handleUploadExtraField.bind(
                                          this,
                                          item.field_name,
                                        )}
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
                                    value={extraTexts?.[item.field_name] || []}
                                    onChange={(list: any[]) =>
                                      this.onChangeExtraTexts(
                                        item.field_name,
                                        list,
                                      )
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
                                          title: this.props.intl.formatMessage({
                                            id: 'content.please-select',
                                          }),
                                          value: 0,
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
                                ) : item.type === 'timeline' ? (
                                  <ProFormText
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    extra={
                                      <div className="mt-small">
                                        <Button
                                          onClick={() =>
                                            this.onAddExtraTimelineItem(
                                              item.field_name,
                                            )
                                          }
                                        >
                                          <FormattedMessage id="content.param.add-timeline" />
                                        </Button>
                                      </div>
                                    }
                                  >
                                    <div className="timeline-container">
                                      <div className="timeline-header">
                                        <ProFormText
                                          label={this.props.intl.formatMessage({
                                            id: 'content.module.field.timeline.title',
                                          })}
                                          name={[
                                            'extra',
                                            item.field_name,
                                            'value',
                                            'title',
                                          ]}
                                          fieldProps={{
                                            onChange: (e: any) => {
                                              this.onChangeExtraTimelineField(
                                                item.field_name,
                                                'title',
                                                e.target.value,
                                              );
                                            },
                                          }}
                                        />
                                        <ProFormTextArea
                                          label={this.props.intl.formatMessage({
                                            id: 'content.module.field.timeline.content',
                                          })}
                                          name={[
                                            'extra',
                                            item.field_name,
                                            'value',
                                            'content',
                                          ]}
                                          fieldProps={{
                                            onChange: (e: any) => {
                                              this.onChangeExtraTimelineField(
                                                item.field_name,
                                                'content',
                                                e.target.value,
                                              );
                                            },
                                          }}
                                        />
                                        <ProFormText
                                          label={this.props.intl.formatMessage({
                                            id: 'content.module.field.timeline.status',
                                          })}
                                          name={[
                                            'extra',
                                            item.field_name,
                                            'value',
                                            'status',
                                          ]}
                                          fieldProps={{
                                            onChange: (e: any) => {
                                              this.onChangeExtraTimelineField(
                                                item.field_name,
                                                'status',
                                                e.target.value,
                                              );
                                            },
                                          }}
                                        />
                                        <ProFormText
                                          name={[
                                            'extra',
                                            item.field_name,
                                            'value',
                                            'images',
                                          ]}
                                          label={this.props.intl.formatMessage({
                                            id: 'content.module.field.timeline.images',
                                          })}
                                        >
                                          {extraTimelines?.[item.field_name]
                                            ?.images?.length
                                            ? extraTimelines[
                                                item.field_name
                                              ].images.map(
                                                (
                                                  inner: string,
                                                  idx: number,
                                                ) => (
                                                  <div
                                                    className="ant-upload-item"
                                                    key={idx}
                                                  >
                                                    <ImageItem
                                                      src={inner}
                                                      size={100}
                                                    />
                                                    <div className="ant-upload-item-action">
                                                      <Tag
                                                        color="red"
                                                        onClick={this.onRemoveExtraTimelineImage.bind(
                                                          this,
                                                          item.field_name,
                                                          idx,
                                                        )}
                                                      >
                                                        <DeleteOutlined />
                                                      </Tag>
                                                    </div>
                                                  </div>
                                                ),
                                              )
                                            : null}
                                          <AttachmentSelect
                                            onSelect={this.handleUploadExtraTimelineImage.bind(
                                              this,
                                              item.field_name,
                                            )}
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
                                        <ProFormText
                                          label={this.props.intl.formatMessage({
                                            id: 'content.module.field.timeline.extra',
                                          })}
                                        >
                                          <div className="text-groups">
                                            <div className="text-group">
                                              <div className="text-key">
                                                Key
                                              </div>
                                              <div className="text-value">
                                                Value
                                              </div>
                                              <div className="text-action"></div>
                                            </div>
                                            {extraTimelines?.[item.field_name]
                                              ?.extra
                                              ? Object.entries(
                                                  extraTimelines[
                                                    item.field_name
                                                  ].extra,
                                                ).map(
                                                  ([extraKey, inner]: [
                                                    string,
                                                    any,
                                                  ]) => (
                                                    <div
                                                      className="text-group"
                                                      key={extraKey}
                                                    >
                                                      <div className="text-key">
                                                        {extraKey}
                                                      </div>
                                                      <div className="text-value">
                                                        {inner}
                                                      </div>
                                                      <div className="text-action">
                                                        <Tag
                                                          color="red"
                                                          onClick={() =>
                                                            this.onReduceExtraTimelineExtra(
                                                              item.field_name,
                                                              extraKey,
                                                            )
                                                          }
                                                        >
                                                          <DeleteOutlined />
                                                        </Tag>
                                                      </div>
                                                    </div>
                                                  ),
                                                )
                                              : null}
                                            <div className="text-group">
                                              <div className="text-key">
                                                <Tag
                                                  color="blue"
                                                  className="add-line"
                                                  onClick={() =>
                                                    this.handleAddTimelineExtra(
                                                      item.field_name,
                                                    )
                                                  }
                                                >
                                                  <FormattedMessage id="content.module.field.timeline.extra.add" />
                                                </Tag>
                                              </div>
                                            </div>
                                          </div>
                                        </ProFormText>
                                      </div>
                                    </div>
                                    <div className="timeline-groups">
                                      {extraTimelines?.[item.field_name]?.items
                                        ?.length
                                        ? extraTimelines[
                                            item.field_name
                                          ].items.map(
                                            (
                                              itemInner: string,
                                              idx: number,
                                            ) => (
                                              <CollapseItem
                                                header={'Item ' + (idx + 1)}
                                                open
                                                showArrow
                                                key={'timeline-item-' + idx}
                                                extra={
                                                  <Space size={16}>
                                                    <Tag
                                                      onClick={(e) => {
                                                        e.stopPropagation();
                                                        this.onMoveUpExtraTimelineItem(
                                                          item.field_name,
                                                          idx,
                                                        );
                                                      }}
                                                    >
                                                      <UpOutlined />
                                                    </Tag>
                                                    <Tag
                                                      onClick={(e) => {
                                                        e.stopPropagation();
                                                        this.onMoveDownExtraTimelineItem(
                                                          item.field_name,
                                                          idx,
                                                        );
                                                      }}
                                                    >
                                                      <DownOutlined />
                                                    </Tag>
                                                    <Tag
                                                      color="red"
                                                      onClick={(e) => {
                                                        e.stopPropagation();
                                                        this.onRemoveExtraTimelineItem(
                                                          item.field_name,
                                                          idx,
                                                        );
                                                      }}
                                                    >
                                                      <DeleteOutlined />
                                                    </Tag>
                                                  </Space>
                                                }
                                              >
                                                <div className="timeline-container">
                                                  <div className="timeline-header">
                                                    <ProFormText
                                                      label={this.props.intl.formatMessage(
                                                        {
                                                          id: 'content.module.field.timeline.title',
                                                        },
                                                      )}
                                                      name={[
                                                        'extra',
                                                        item.field_name,
                                                        'value',
                                                        'items',
                                                        idx,
                                                        'title',
                                                      ]}
                                                      fieldProps={{
                                                        onChange: (e: any) => {
                                                          this.onChangeExtraTimelineItemField(
                                                            item.field_name,
                                                            idx,
                                                            'title',
                                                            e.target.value,
                                                          );
                                                        },
                                                      }}
                                                    />
                                                    <ProFormTextArea
                                                      label={this.props.intl.formatMessage(
                                                        {
                                                          id: 'content.module.field.timeline.content',
                                                        },
                                                      )}
                                                      name={[
                                                        'extra',
                                                        item.field_name,
                                                        'value',
                                                        'items',
                                                        idx,
                                                        'content',
                                                      ]}
                                                      fieldProps={{
                                                        onChange: (e: any) => {
                                                          this.onChangeExtraTimelineItemField(
                                                            item.field_name,
                                                            idx,
                                                            'content',
                                                            e.target.value,
                                                          );
                                                        },
                                                      }}
                                                    />
                                                    <ProFormText
                                                      label={this.props.intl.formatMessage(
                                                        {
                                                          id: 'content.module.field.timeline.status',
                                                        },
                                                      )}
                                                      name={[
                                                        'extra',
                                                        item.field_name,
                                                        'value',
                                                        'items',
                                                        idx,
                                                        'status',
                                                      ]}
                                                      fieldProps={{
                                                        onChange: (e: any) => {
                                                          this.onChangeExtraTimelineItemField(
                                                            item.field_name,
                                                            idx,
                                                            'status',
                                                            e.target.value,
                                                          );
                                                        },
                                                      }}
                                                    />
                                                    <ProFormText
                                                      name={[
                                                        'extra',
                                                        item.field_name,
                                                        'value',
                                                        'items',
                                                        idx,
                                                        'images',
                                                      ]}
                                                      label={this.props.intl.formatMessage(
                                                        {
                                                          id: 'content.module.field.timeline.images',
                                                        },
                                                      )}
                                                    >
                                                      {extraTimelines?.[
                                                        item.field_name
                                                      ]?.items[idx]?.images
                                                        ?.length
                                                        ? extraTimelines[
                                                            item.field_name
                                                          ].items[
                                                            idx
                                                          ].images.map(
                                                            (
                                                              imgInner: string,
                                                              imgIdx: number,
                                                            ) => (
                                                              <div
                                                                className="ant-upload-item"
                                                                key={imgIdx}
                                                              >
                                                                <ImageItem
                                                                  src={imgInner}
                                                                  size={100}
                                                                />
                                                                <div className="ant-upload-item-action">
                                                                  <Tag
                                                                    color="red"
                                                                    onClick={this.onRemoveExtraTimelineItemImage.bind(
                                                                      this,
                                                                      item.field_name,
                                                                      idx,
                                                                      imgIdx,
                                                                    )}
                                                                  >
                                                                    <DeleteOutlined />
                                                                  </Tag>
                                                                </div>
                                                              </div>
                                                            ),
                                                          )
                                                        : null}
                                                      <AttachmentSelect
                                                        onSelect={this.handleUploadExtraTimelineItemImage.bind(
                                                          this,
                                                          item.field_name,
                                                          idx,
                                                        )}
                                                        open={false}
                                                        multiple={true}
                                                      >
                                                        <div className="ant-upload-item">
                                                          <div className="add">
                                                            <PlusOutlined />
                                                            <div
                                                              style={{
                                                                marginTop: 8,
                                                              }}
                                                            >
                                                              <FormattedMessage id="setting.system.upload" />
                                                            </div>
                                                          </div>
                                                        </div>
                                                      </AttachmentSelect>
                                                    </ProFormText>
                                                    <ProFormText
                                                      label={this.props.intl.formatMessage(
                                                        {
                                                          id: 'content.module.field.timeline.extra',
                                                        },
                                                      )}
                                                    >
                                                      <div className="text-groups">
                                                        <div className="text-group">
                                                          <div className="text-key">
                                                            Key
                                                          </div>
                                                          <div className="text-value">
                                                            Value
                                                          </div>
                                                          <div className="text-action"></div>
                                                        </div>
                                                        {extraTimelines?.[
                                                          item.field_name
                                                        ]?.items[idx]?.extra
                                                          ? Object.entries(
                                                              extraTimelines[
                                                                item.field_name
                                                              ].items[idx]
                                                                .extra,
                                                            ).map(
                                                              ([
                                                                extraKey,
                                                                inner,
                                                              ]: [
                                                                string,
                                                                any,
                                                              ]) => (
                                                                <div
                                                                  className="text-group"
                                                                  key={extraKey}
                                                                >
                                                                  <div className="text-key">
                                                                    {extraKey}
                                                                  </div>
                                                                  <div className="text-value">
                                                                    {inner}
                                                                  </div>
                                                                  <div className="text-action">
                                                                    <Tag
                                                                      color="red"
                                                                      onClick={() =>
                                                                        this.onReduceExtraTimelineItemExtra(
                                                                          item.field_name,
                                                                          idx,
                                                                          extraKey,
                                                                        )
                                                                      }
                                                                    >
                                                                      <DeleteOutlined />
                                                                    </Tag>
                                                                  </div>
                                                                </div>
                                                              ),
                                                            )
                                                          : null}
                                                        <div className="text-group">
                                                          <div className="text-key">
                                                            <Tag
                                                              color="blue"
                                                              className="add-line"
                                                              onClick={() =>
                                                                this.handleAddTimelineItemExtra(
                                                                  item.field_name,
                                                                  idx,
                                                                )
                                                              }
                                                            >
                                                              <FormattedMessage id="content.module.field.timeline.extra.add" />
                                                            </Tag>
                                                          </div>
                                                        </div>
                                                      </div>
                                                    </ProFormText>
                                                  </div>
                                                </div>
                                              </CollapseItem>
                                            ),
                                          )
                                        : null}
                                    </div>
                                  </ProFormText>
                                ) : item.type === 'date' ? (
                                  <ProFormDatePicker
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    required={item.required ? true : false}
                                    placeholder={
                                      item.content &&
                                      this.props.intl.formatMessage({
                                        id: 'content.param.default',
                                      }) + item.content
                                    }
                                  />
                                ) : item.type === 'time' ? (
                                  <ProFormTimePicker
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    required={item.required ? true : false}
                                    placeholder={
                                      item.content &&
                                      this.props.intl.formatMessage({
                                        id: 'content.param.default',
                                      }) + item.content
                                    }
                                  />
                                ) : item.type === 'datetime' ? (
                                  <ProFormDateTimePicker
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                    required={item.required ? true : false}
                                    placeholder={
                                      item.content &&
                                      this.props.intl.formatMessage({
                                        id: 'content.param.default',
                                      }) + item.content
                                    }
                                  />
                                ) : item.type === 'color' ? (
                                  <ProFormText
                                    name={['extra', item.field_name, 'value']}
                                    label={item.name}
                                  >
                                    <SelectColor
                                      defaultValue={
                                        archive.extra?.[item.field_name]
                                          ?.value || null
                                      }
                                      showText
                                      onChangeComplete={(value) => {
                                        this.handleChangeExtraField(
                                          item.field_name,
                                          value.toHexString(),
                                        );
                                      }}
                                    />
                                  </ProFormText>
                                ) : null}
                              </Col>
                            ),
                        )}
                      </Row>
                      {module.fields?.map(
                        (item: any, index: number) =>
                          item.type === 'editor' && (
                            <ProFormText
                              key={index}
                              label={item.name}
                              required={item.required ? true : false}
                              extra={
                                item.content &&
                                this.props.intl.formatMessage({
                                  id: 'content.param.default',
                                }) + item.content
                              }
                            >
                              {contentSetting.editor === 'markdown' ? (
                                <MarkdownEditor
                                  className="mb-normal"
                                  setContent={this.setExtraContent.bind(
                                    this,
                                    item.field_name,
                                  )}
                                  content={extraContent[item.field_name] || ''}
                                  ref={null}
                                />
                              ) : contentSetting.editor === 'simple' ? (
                                <SimpleEditor
                                  className="mb-normal"
                                  setContent={this.setExtraContent.bind(
                                    this,
                                    item.field_name,
                                  )}
                                  content={extraContent[item.field_name] || ''}
                                  ref={null}
                                />
                              ) : (
                                <NewAiEditor
                                  className="mb-normal"
                                  setContent={this.setExtraContent.bind(
                                    this,
                                    item.field_name,
                                  )}
                                  content={extraContent[item.field_name] || ''}
                                  key={item.field_name}
                                  field={item.field_name}
                                  ref={null}
                                />
                              )}
                            </ProFormText>
                          ),
                      )}
                    </CollapseItem>
                  )}
                  <Space wrap size={8} className="mt-normal mb-normal">
                    <span style={{ color: '#999' }}>
                      <FormattedMessage id="content.geo.ai.label" />
                    </span>
                    <Button
                      size="small"
                      onClick={() => this.openGeoAi('answer_block')}
                    >
                      <FormattedMessage id="content.geo.ai.answer" />
                    </Button>
                    <Button
                      size="small"
                      onClick={() => this.openGeoAi('key_points')}
                    >
                      <FormattedMessage id="content.geo.ai.points" />
                    </Button>
                    <Button
                      size="small"
                      onClick={() => this.openGeoAi('faq')}
                    >
                      <FormattedMessage id="content.geo.ai.faq" />
                    </Button>
                    <Button
                      size="small"
                      onClick={() => this.openGeoAi('sources')}
                    >
                      <FormattedMessage id="content.geo.ai.sources" />
                    </Button>
                  </Space>
                  {contentSetting.editor === 'markdown' ? (
                    <MarkdownEditor
                      className="mb-normal"
                      setContent={this.setContent}
                      content={content}
                      ref={this.editorRef}
                    />
                  ) : contentSetting.editor === 'simple' ? (
                    <SimpleEditor
                      className="mb-normal"
                      setContent={this.setContent}
                      content={content}
                      ref={this.editorRef}
                    />
                  ) : (
                    <NewAiEditor
                      className="mb-normal"
                      setContent={this.setContent}
                      content={content}
                      key="content"
                      field="content"
                      ref={this.editorRef}
                    />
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
                            this.onSubmit(
                              this.formRef.current?.getFieldsFormatValue?.() ||
                                {},
                            );
                          }}
                        >
                          <FormattedMessage id="content.submit.ok" />
                        </Button>
                      </Col>
                      <Col span={12}>
                        <Button
                          block
                          onClick={() => {
                            const values =
                              this.formRef.current?.getFieldsFormatValue?.() ||
                              {};
                            values.draft = true;
                            this.onSubmit(values);
                          }}
                        >
                          <FormattedMessage id="content.submit.draft" />
                        </Button>
                      </Col>
                      <Col span={12}>
                        <Button
                          block
                          onClick={() => {
                            this.aiGenerateArticle();
                          }}
                        >
                          <FormattedMessage id="content.submit.aigenerate" />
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
                    </Row>
                  </div>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.category.name',
                    })}
                  >
                    <ProFormSelect
                      //label="所属分类"
                      name="category_id"
                      width="lg"
                      options={categories.map((cat: any) => ({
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
                        onChange: this.onChangeSelectCategory,
                      }}
                      extra={
                        <div>
                          <FormattedMessage id="content.module.name" />:{' '}
                          {module.name}
                        </div>
                      }
                    />
                    <ProFormSelect
                      name="related_category_id"
                      width="lg"
                      label={this.props.intl.formatMessage({
                        id: 'content.archive.related-product-category',
                      })}
                      request={async () => {
                        const res = await getCategories({
                          type: 1,
                          module_id: 2,
                        });
                        return (res.data || []).map((cat: any) => ({
                          label:
                            cat.parents?.length > 0
                              ? `${cat.parents
                                  .map((parent: any) => parent.title)
                                  .join(' > ')} > ${cat.title}`
                              : cat.title,
                          value: cat.id,
                          disabled: cat.status !== 1,
                        }));
                      }}
                      fieldProps={{
                        allowClear: true,
                        showSearch: true,
                        optionFilterProp: 'label',
                      }}
                      extra={
                        <div>
                          <FormattedMessage id="content.archive.related-product-category.description" />
                        </div>
                      }
                    />
                    {contentSetting.multi_category === 1 && (
                      <ProFormSelect
                        name="category_ids"
                        width="lg"
                        mode="multiple"
                        options={categories.map((cat: any) => ({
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
                        extra={
                          <div>
                            <FormattedMessage id="content.archive.related-category.description" />
                          </div>
                        }
                      />
                    )}
                  </Card>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.images.name',
                    })}
                  >
                    <ProFormText>
                      {archive.images?.length
                        ? archive.images.map((item: string, index: number) => (
                            <div
                              className={
                                'ant-upload-item' +
                                (this.state.dragImageIndex === index
                                  ? ' drag-over'
                                  : '')
                              }
                              key={index}
                              draggable
                              onDragStart={() => this.handleDragStart(index)}
                              onDragOver={(e) => this.handleDragOver(e, index)}
                              onDragEnd={this.handleDragEnd}
                              onDrop={this.handleDrop}
                            >
                              <ImageItem src={item} size={100} />
                              <div className="ant-upload-item-action">
                                <Tag
                                  onClick={this.handleMoveImages.bind(
                                    this,
                                    index,
                                    'up',
                                  )}
                                >
                                  <LeftOutlined />
                                </Tag>
                                <Tag
                                  color="red"
                                  onClick={this.handleCleanLogo.bind(
                                    this,
                                    index,
                                  )}
                                >
                                  <DeleteOutlined />
                                </Tag>
                                <Tag
                                  onClick={this.handleMoveImages.bind(
                                    this,
                                    index,
                                    'down',
                                  )}
                                >
                                  <RightOutlined />
                                </Tag>
                              </div>
                            </div>
                          ))
                        : null}
                      <AttachmentSelect
                        onSelect={this.handleSelectImages}
                        open={false}
                        type={1}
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
                  </Card>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.url-token.name',
                    })}
                  >
                    <ProFormText
                      name="url_token"
                      placeholder={this.props.intl.formatMessage({
                        id: 'content.url-token.placeholder',
                      })}
                      extra={this.props.intl.formatMessage({
                        id: 'content.url-token.tips',
                      })}
                    />
                  </Card>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.create-time.name',
                    })}
                  >
                    <ProFormDateTimePicker
                      name="created_moment"
                      placeholder={this.props.intl.formatMessage({
                        id: 'content.url-token.placeholder',
                      })}
                      extra={this.props.intl.formatMessage({
                        id: 'content.create-time.description',
                      })}
                      transform={(value) => {
                        return {
                          created_time: value ? dayjs(value).unix() : 0,
                        };
                      }}
                    />
                  </Card>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.tag.name',
                    })}
                  >
                    <ProFormSelect
                      mode="tags"
                      name="tags"
                      valueEnum={searchedTags}
                      placeholder={this.props.intl.formatMessage({
                        id: 'content.tag.placeholder',
                      })}
                      fieldProps={{
                        tokenSeparators: [',', '，'],
                        onInputKeyDown: this.onChangeTagInput,
                        onFocus: this.onChangeTagInput,
                      }}
                      extra={this.props.intl.formatMessage({
                        id: 'content.tag.placeholder',
                      })}
                    />
                  </Card>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.author.name',
                    })}
                    extra={
                      <Tag
                        className="link"
                        onClick={() => {
                          history.push('/plugin/commerce/user');
                        }}
                      >
                        <FormattedMessage id="setting.action.add" />
                      </Tag>
                    }
                  >
                    <ProFormSelect
                      name="user_id"
                      showSearch
                      options={searchUsers.map((a: any) => ({
                        label: a.user_name,
                        value: a.id,
                      }))}
                      fieldProps={{
                        onSearch: (e) => {
                          this.onSearchUsers(e);
                        },
                      }}
                    />
                  </Card>
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.parent_id.name',
                    })}
                  >
                    <ProFormSelect
                      name="parent_id"
                      showSearch
                      options={searchArchives.map((a: any) => ({
                        title: a.title,
                        label: a.title,
                        value: a.id,
                        disabled: a.id === archive.id,
                      }))}
                      fieldProps={{
                        onSearch: (e) => {
                          this.onSearchArchives(e);
                        },
                      }}
                    />
                  </Card>
                  {placeSetting.open && (
                    <Card
                      className="aside-card"
                      size="small"
                      title={this.props.intl.formatMessage({
                        id: 'content.place.title',
                      })}
                    >
                      <ProFormSelect
                        showSearch
                        name="place_id"
                        options={[
                          {
                            title: this.props.intl.formatMessage({
                              id: 'content.parent_id.empty',
                            }),
                            value: 0,
                            status: 1,
                          },
                        ]
                          .concat(places || [])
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
                          filterOption: false,
                          loading: placeLoading,
                          onSearch: this.handlePlaceSearch,
                          onChange: this.handlePlaceChange,
                        }}
                      />
                    </Card>
                  )}
                  <Card
                    className="aside-card"
                    size="small"
                    title={this.props.intl.formatMessage({
                      id: 'content.relation.name',
                    })}
                    extra={
                      <Tag
                        className="link"
                        onClick={this.handleShowArchiveSearchs}
                      >
                        <FormattedMessage id="setting.action.add" />
                      </Tag>
                    }
                  >
                    {relations.map((item: any, index: number) => (
                      <div className="relation-item" key={item.id}>
                        <div className="name">{item.title}</div>
                        <div
                          className="close link"
                          onClick={this.handleRemoveRelation.bind(this, index)}
                        >
                          <CloseOutlined />
                        </div>
                      </div>
                    ))}
                  </Card>
                </Col>
              </Row>
            </ProForm>
          )}
        </Card>
        {keywordsVisible && (
          <Keywords
            open={keywordsVisible}
            onCancel={this.handleHideKeywords}
            onSubmit={this.handleSelectedKeywords}
          />
        )}
        {aiVisible && (
          <AiGenerate
            open={aiVisible}
            title={aiTitle}
            editor={contentSetting.editor}
            onCancel={this.onHideAiGenerate}
            onSubmit={this.onFinishAiGenerate}
          />
        )}
        {geoAiVisible && (
          <Modal
            open
            width={720}
            title={this.props.intl.formatMessage({
              id: this.geoAiTitleId(),
            })}
            confirmLoading={geoAiLoading}
            okText={this.props.intl.formatMessage({
              id: this.geoAiOkTextId(),
            })}
            cancelText={this.props.intl.formatMessage({
              id: 'content.geo.ai.cancel',
            })}
            okButtonProps={{
              disabled: geoAiLoading || !geoAiResult || !geoAiChecked,
            }}
            onOk={this.insertGeoAi}
            onCancel={() => this.setState({ geoAiVisible: false })}
          >
            {geoAiLoading ? (
              <div style={{ padding: 32, textAlign: 'center' }}>
                <Spin />
              </div>
            ) : (
              <>
                {geoAiKind === 'faq' && !this.geoAiFaqField() && (
                  <Alert
                    type="warning"
                    showIcon
                    style={{ marginBottom: 12 }}
                    message={this.props.intl.formatMessage({
                      id: 'content.geo.ai.faq.nofield',
                    })}
                    description={
                      <span>
                        {this.props.intl.formatMessage({
                          id: 'content.geo.ai.faq.nofield.desc',
                        })}{' '}
                        <a onClick={this.goGeoAiFaqConfig}>
                          {this.props.intl.formatMessage({
                            id: 'content.geo.ai.faq.nofield.link',
                          })}
                        </a>
                      </span>
                    }
                  />
                )}
                {geoAiKind === 'key_points' && !this.geoAiPointsField() && (
                  <Alert
                    type="warning"
                    showIcon
                    style={{ marginBottom: 12 }}
                    message={this.props.intl.formatMessage({
                      id: 'content.geo.ai.points.nofield',
                    })}
                    description={
                      <span>
                        {this.props.intl.formatMessage({
                          id: 'content.geo.ai.points.nofield.desc',
                        })}{' '}
                        <a onClick={this.goGeoAiFaqConfig}>
                          {this.props.intl.formatMessage({
                            id: 'content.geo.ai.points.nofield.link',
                          })}
                        </a>
                      </span>
                    }
                  />
                )}
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginBottom: 12 }}
                  message={this.props.intl.formatMessage({
                    id: 'content.geo.ai.manual',
                  })}
                  description={this.props.intl.formatMessage({
                    id: 'content.geo.ai.manual.desc',
                  })}
                />
                {geoAiResult?.warnings?.length > 0 && (
                  <Alert
                    type="info"
                    showIcon
                    style={{ marginBottom: 12 }}
                    message={geoAiResult.warnings.join('；')}
                  />
                )}
                {geoAiKind === 'sources' && (
                  <Space wrap size={4} style={{ marginBottom: 12 }}>
                    {(geoAiResult?.items || []).map(
                      (item: any, idx: number) => (
                        <Tag color="orange" key={idx}>
                          {item.text}（{item.status}）
                        </Tag>
                      ),
                    )}
                  </Space>
                )}
                {geoAiKind === 'faq' ? (
                  <div style={{ maxHeight: 360, overflow: 'auto' }}>
                    {(geoAiResult?.items || []).map(
                      (item: any, idx: number) => (
                        <div
                          key={idx}
                          style={{
                            border: '1px solid #f0f0f0',
                            borderRadius: 6,
                            padding: 12,
                            marginBottom: 8,
                          }}
                        >
                          <Input.TextArea
                            value={item.question || ''}
                            onChange={(e) =>
                              this.onChangeGeoAiFaqItem(
                                idx,
                                'question',
                                e.target.value,
                              )
                            }
                            autoSize={{ minRows: 1, maxRows: 3 }}
                            placeholder={this.props.intl.formatMessage({
                              id: 'content.module.field.schema-role.faq.question',
                            })}
                          />
                          <Input.TextArea
                            value={item.answer || ''}
                            onChange={(e) =>
                              this.onChangeGeoAiFaqItem(
                                idx,
                                'answer',
                                e.target.value,
                              )
                            }
                            autoSize={{ minRows: 1, maxRows: 4 }}
                            style={{ marginTop: 8 }}
                            placeholder={this.props.intl.formatMessage({
                              id: 'content.module.field.schema-role.faq.answer',
                            })}
                          />
                        </div>
                      ),
                    )}
                  </div>
                ) : contentSetting.editor === 'markdown' ? (
                  <Input.TextArea
                    value={geoAiResult?.text || ''}
                    onChange={this.onChangeGeoAiText}
                    autoSize={{ minRows: 6, maxRows: 16 }}
                  />
                ) : (
                  <div
                    style={{
                      border: '1px solid #f0f0f0',
                      borderRadius: 6,
                      padding: 12,
                      maxHeight: 360,
                      overflow: 'auto',
                    }}
                    dangerouslySetInnerHTML={{
                      __html: geoAiResult?.html || '',
                    }}
                  />
                )}
                {geoAiKind === 'answer_block' &&
                  (this.getGeoAiCurrentDescription() ? (
                    <div style={{ marginBottom: 12, marginTop: 12 }}>
                      <div style={{ marginBottom: 8 }}>
                        <FormattedMessage id="content.geo.ai.answer.desc.conflict" />
                      </div>
                      <Radio.Group
                        value={geoAiAnswerReplace}
                        onChange={(e) =>
                          this.setState({
                            geoAiAnswerReplace: e.target.value,
                          })
                        }
                      >
                        <Radio value={false}>
                          <FormattedMessage id="content.geo.ai.answer.desc.keep" />
                        </Radio>
                        <Radio value={true}>
                          <FormattedMessage id="content.geo.ai.answer.desc.replace" />
                        </Radio>
                      </Radio.Group>
                    </div>
                  ) : (
                    <Alert
                      type="info"
                      showIcon
                      style={{ marginBottom: 12 }}
                      message={this.props.intl.formatMessage({
                        id: 'content.geo.ai.answer.desc.empty',
                      })}
                    />
                  ))}
                <div style={{ marginTop: 12 }}>
                  <Checkbox
                    checked={geoAiChecked}
                    onChange={(e) =>
                      this.setState({ geoAiChecked: e.target.checked })
                    }
                  >
                    <FormattedMessage id="content.geo.ai.confirm" />
                  </Checkbox>
                </div>
              </>
            )}
          </Modal>
        )}
        {aiTdkVisible && (
          <AiGetTdk
            open={aiTdkVisible}
            content={content}
            onCancel={this.onHideAiTdkVisible}
            onSubmit={this.onFinishAiTdk}
          />
        )}
        {archiveSearchVisible && (
          <ArchiveSearch
            open={archiveSearchVisible}
            onCancel={this.handleHideArchiveSearchs}
            onSubmit={this.handleSelectedArchives}
          />
        )}
        {timelineExtraVisible && (
          <ModalForm
            width={600}
            title={this.props.intl.formatMessage({
              id: 'content.module.field.timeline.extra',
            })}
            open={timelineExtraVisible}
            layout="vertical"
            onOpenChange={(flag) => {
              if (!flag) {
                this.setState({ timelineExtraVisible: false });
              }
            }}
            onFinish={async (values) => {
              if (timelineItemIndex < 0) {
                this.onChangeExtraTimelineExtra(
                  timelineField,
                  values.key,
                  values.value,
                );
              } else {
                this.onChangeExtraTimelineItemExtra(
                  timelineField,
                  timelineItemIndex,
                  values.key,
                  values.value,
                );
              }
              this.setState({ timelineExtraVisible: false });
            }}
          >
            <ProFormText name="key" label="Key" />
            <ProFormText name="value" label="Value" />
          </ModalForm>
        )}
      </NewContainer>
    );
  }
}

export default injectIntl(ArchiveForm);
