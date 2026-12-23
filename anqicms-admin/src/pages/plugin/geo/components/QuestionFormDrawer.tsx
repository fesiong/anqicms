import { saveGeoQuestion, type GeoQuestionRow } from '@/services';
import { GEO_FUNNEL_STAGES, GEO_INTENT_TYPES } from '../utils';
import { useIntl } from '@umijs/max';
import {
  Button,
  Drawer,
  Form,
  Input,
  InputNumber,
  message,
  Select,
  Space,
} from 'antd';
import React, { useEffect, useState } from 'react';
import LocaleAutoComplete from './LocaleAutoComplete';

export type QuestionFormDrawerProps = {
  open: boolean;
  record: GeoQuestionRow | null;
  onClose: () => void;
  onSaved: () => void;
};

const QuestionFormDrawer: React.FC<QuestionFormDrawerProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [form] = Form.useForm();
  const [saving, setSaving] = useState<boolean>(false);
  const isEdit = !!props.record?.id;

  useEffect(() => {
    if (props.open) {
      if (props.record) {
        form.setFieldsValue({
          question: props.record.question,
          intent_type: props.record.intent_type,
          funnel_stage: props.record.funnel_stage,
          locale: props.record.locale || 'zh-CN',
          region_code: props.record.region_code || '',
          place_id: props.record.place_id || 0,
          business_id: props.record.business_id || 0,
          priority: props.record.priority || 2,
          status: props.record.status,
          tags: props.record.tags || [],
          target_urls: props.record.target_urls || [],
          notes: props.record.notes || '',
        });
      } else {
        form.resetFields();
        form.setFieldsValue({
          locale: 'zh-CN',
          priority: 2,
          status: 1,
          place_id: 0,
          business_id: 0,
          tags: [],
          target_urls: [],
        });
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.record]);

  const onFinish = async (values: any) => {
    setSaving(true);
    try {
      const body: Record<string, any> = {
        id: props.record?.id || 0,
        question: (values.question || '').trim(),
        intent_type: values.intent_type,
        funnel_stage: values.funnel_stage,
        locale: values.locale || 'zh-CN',
        region_code: values.region_code || '',
        place_id: Number(values.place_id) || 0,
        business_id: Number(values.business_id) || 0,
        priority: Number(values.priority) || 2,
        status: Number(values.status),
        tags: values.tags || [],
        target_urls: values.target_urls || [],
        notes: values.notes || '',
      };
      const res = await saveGeoQuestion(body);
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

  const intentOptions = GEO_INTENT_TYPES.map((v) => ({
    label: t(`plugin.geo.intent.${v}`),
    value: v,
  }));
  const funnelOptions = GEO_FUNNEL_STAGES.map((v) => ({
    label: t(`plugin.geo.funnel.${v}`),
    value: v,
  }));

  return (
    <Drawer
      title={
        isEdit
          ? t('plugin.geo.question.edit')
          : t('plugin.geo.question.add')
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
          <Button
            type="primary"
            loading={saving}
            onClick={() => form.submit()}
          >
            {t('plugin.geo.common.save')}
          </Button>
        </Space>
      }
    >
      <Form form={form} layout="vertical" onFinish={onFinish}>
        <Form.Item
          name="question"
          label={t('plugin.geo.question.questionText')}
          rules={[{ required: true, max: 500 }]}
        >
          <Input.TextArea rows={3} maxLength={500} showCount />
        </Form.Item>
        <Space wrap size={16}>
          <Form.Item
            name="intent_type"
            label={t('plugin.geo.question.intent_type')}
            rules={[{ required: true }]}
            style={{ minWidth: 200 }}
          >
            <Select options={intentOptions} />
          </Form.Item>
          <Form.Item
            name="funnel_stage"
            label={t('plugin.geo.question.funnel_stage')}
            rules={[{ required: true }]}
            style={{ minWidth: 200 }}
          >
            <Select options={funnelOptions} />
          </Form.Item>
        </Space>
        <Space wrap size={16}>
          <Form.Item name="locale" label={t('plugin.geo.common.locale')}>
            <LocaleAutoComplete style={{ width: 180 }} />
          </Form.Item>
          <Form.Item name="region_code" label={t('plugin.geo.question.region_code')}>
            <Input maxLength={32} />
          </Form.Item>
          <Form.Item name="place_id" label={t('plugin.geo.question.place_id')}>
            <InputNumber min={0} />
          </Form.Item>
          <Form.Item name="business_id" label={t('plugin.geo.question.business_id')}>
            <InputNumber min={0} />
          </Form.Item>
        </Space>
        <Space wrap size={16}>
          <Form.Item name="priority" label={t('plugin.geo.common.priority')}>
            <Select
              options={[
                { label: t('plugin.geo.question.priority.low'), value: 1 },
                { label: t('plugin.geo.question.priority.normal'), value: 2 },
                { label: t('plugin.geo.question.priority.high'), value: 3 },
              ]}
            />
          </Form.Item>
          <Form.Item name="status" label={t('plugin.geo.common.status')}>
            <Select
              options={[
                { label: t('plugin.geo.question.status.active'), value: 1 },
                { label: t('plugin.geo.question.status.paused'), value: 0 },
                { label: t('plugin.geo.question.status.archived'), value: 2 },
              ]}
            />
          </Form.Item>
        </Space>
        <Form.Item name="tags" label={t('plugin.geo.question.tag')}>
          <Select
            mode="tags"
            tokenSeparators={[',', '，']}
            placeholder={t('plugin.geo.question.placeholder')}
          />
        </Form.Item>
        <Form.Item name="target_urls" label={t('plugin.geo.question.target_urls')}>
          <Select
            mode="tags"
            tokenSeparators={[',', '，']}
            placeholder="https://"
          />
        </Form.Item>
        <Form.Item name="notes" label={t('plugin.geo.common.notes')}>
          <Input.TextArea rows={3} maxLength={1000} showCount />
        </Form.Item>
      </Form>
    </Drawer>
  );
};

export default QuestionFormDrawer;
