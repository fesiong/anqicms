import {
  getGeoQuestions,
  saveGeoSource,
  type GeoSourceRow,
} from '@/services';
import { GEO_SOURCE_TYPES, isSafeHttpUrl } from '../utils';
import { useIntl } from '@umijs/max';
import {
  Button,
  DatePicker,
  Drawer,
  Form,
  Input,
  message,
  Select,
  Space,
} from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useState } from 'react';

export type SourceFormDrawerProps = {
  open: boolean;
  record: GeoSourceRow | null;
  onClose: () => void;
  onSaved: () => void;
};

const SourceFormDrawer: React.FC<SourceFormDrawerProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [form] = Form.useForm();
  const [saving, setSaving] = useState<boolean>(false);
  const [questionOptions, setQuestionOptions] = useState<
    { label: string; value: number }[]
  >([]);
  const isEdit = !!props.record?.id;

  useEffect(() => {
    if (!props.open) return;
    getGeoQuestions({ current: 1, pageSize: 100 })
      .then((res) => {
        const questions = (res.data || []) as any[];
        setQuestionOptions(
          questions.map((q) => ({ label: q.question, value: q.id })),
        );
      })
      .catch(() => undefined);

    if (props.record) {
      form.setFieldsValue({
        title: props.record.title,
        url: props.record.url,
        source_type: props.record.source_type,
        publisher: props.record.publisher || '',
        published_at: props.record.published_at
          ? dayjs(props.record.published_at * 1000)
          : null,
        publish_status: props.record.publish_status,
        next_review_at: props.record.next_review_at
          ? dayjs(props.record.next_review_at * 1000)
          : null,
        notes: props.record.notes || '',
        question_ids: props.record.question_ids || [],
      });
    } else {
      form.resetFields();
      form.setFieldsValue({
        source_type: 'other',
        publish_status: 0,
        question_ids: [],
      });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.record]);

  const onFinish = async (values: any) => {
    if (!isSafeHttpUrl(values.url)) {
      message.error(t('plugin.geo.source.urlInvalid'));
      return;
    }
    setSaving(true);
    try {
      const body: Record<string, any> = {
        id: props.record?.id || 0,
        title: (values.title || '').trim(),
        url: values.url,
        source_type: values.source_type,
        publisher: values.publisher || '',
        published_at: values.published_at ? values.published_at.unix() : 0,
        publish_status: Number(values.publish_status),
        next_review_at: values.next_review_at
          ? values.next_review_at.unix()
          : 0,
        notes: values.notes || '',
        question_ids: values.question_ids || [],
      };
      const res = await saveGeoSource(body);
      if (res.code !== 0) {
        const dupId = res.data?.duplicate_id;
        message.error(
          dupId
            ? `${res.msg}（ID: ${dupId}）`
            : res.msg || t('plugin.geo.common.saveFailed'),
        );
        return;
      }
      message.success(res.msg || t('plugin.geo.common.saveSuccess'));
      props.onSaved();
      props.onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <Drawer
      title={
        isEdit
          ? t('plugin.geo.source.edit')
          : t('plugin.geo.source.add')
      }
      open={props.open}
      width={560}
      onClose={props.onClose}
      destroyOnClose
      footer={
        <Space style={{ float: 'right' }}>
          <Button onClick={props.onClose}>
            {t('plugin.geo.common.cancel')}
          </Button>
          <Button type="primary" loading={saving} onClick={() => form.submit()}>
            {t('plugin.geo.common.save')}
          </Button>
        </Space>
      }
    >
      <Form form={form} layout="vertical" onFinish={onFinish}>
        <Form.Item
          name="title"
          label={t('plugin.geo.source.title_col')}
          rules={[{ required: true, max: 255 }]}
        >
          <Input maxLength={255} showCount />
        </Form.Item>
        <Form.Item
          name="url"
          label={t('plugin.geo.source.url')}
          rules={[{ required: true, max: 1000 }]}
        >
          <Input placeholder="https://" />
        </Form.Item>
        <Space wrap size={16}>
          <Form.Item name="source_type" label={t('plugin.geo.source.source_type')}>
            <Select
              options={GEO_SOURCE_TYPES.map((v) => ({
                label: t(`plugin.geo.source.type.${v}`),
                value: v,
              }))}
            />
          </Form.Item>
          <Form.Item name="publisher" label={t('plugin.geo.source.publisher')}>
            <Input maxLength={128} />
          </Form.Item>
          <Form.Item name="publish_status" label={t('plugin.geo.source.publish_status')}>
            <Select
              options={[0, 1, 2, 3, 4].map((v) => ({
                label: t(`plugin.geo.source.publish.${v}`),
                value: v,
              }))}
            />
          </Form.Item>
        </Space>
        <Space wrap size={16}>
          <Form.Item name="published_at" label={t('plugin.geo.source.published_at')}>
            <DatePicker showTime />
          </Form.Item>
          <Form.Item name="next_review_at" label={t('plugin.geo.source.next_review_at')}>
            <DatePicker showTime />
          </Form.Item>
        </Space>
        <Form.Item name="question_ids" label={t('plugin.geo.source.question_ids')}>
          <Select mode="multiple" options={questionOptions} showSearch />
        </Form.Item>
        <Form.Item name="notes" label={t('plugin.geo.common.notes')}>
          <Input.TextArea rows={3} maxLength={1000} showCount />
        </Form.Item>
      </Form>
    </Drawer>
  );
};

export default SourceFormDrawer;
