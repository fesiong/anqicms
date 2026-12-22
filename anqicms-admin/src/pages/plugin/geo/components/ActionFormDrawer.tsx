import {
  saveGeoAction,
  type GeoActionItem,
  type GeoActionSourceType,
} from '@/services';
import { useIntl } from '@umijs/max';
import {
  Button,
  DatePicker,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  message,
  Select,
  Space,
} from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useState } from 'react';

export type GeoActionPreset = {
  source_type: GeoActionSourceType;
  audit_id?: number;
  check_id?: string;
  question_id?: number;
  sample_id?: number;
  source_id?: number;
  title?: string;
  detail?: string;
  suggestion?: string;
  priority?: number;
  owner_admin_id?: number;
  due_at?: number;
  status?: number;
};

export type ActionFormDrawerProps = {
  open: boolean;
  record: GeoActionItem | null;
  preset: GeoActionPreset | null;
  onClose: () => void;
  onSaved: () => void;
};

const ActionFormDrawer: React.FC<ActionFormDrawerProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [form] = Form.useForm();
  const [saving, setSaving] = useState<boolean>(false);
  const source = props.record
    ? {
        source_type: props.record.source_type,
        audit_id: props.record.audit_id,
        check_id: props.record.check_id,
        question_id: props.record.question_id,
        sample_id: props.record.sample_id,
        source_id: props.record.source_id,
      }
    : props.preset || null;

  useEffect(() => {
    if (props.open) {
      if (props.record) {
        form.setFieldsValue({
          title: props.record.title,
          detail: props.record.detail,
          suggestion: props.record.suggestion,
          priority: props.record.priority || 2,
          owner_admin_id: props.record.owner_admin_id || 0,
          due_at: props.record.done_at
            ? dayjs(props.record.due_at * 1000)
            : props.record.due_at
              ? dayjs(props.record.due_at * 1000)
              : null,
          status: props.record.status ?? 0,
          result_note: props.record.result_note,
        });
      } else {
        form.resetFields();
        form.setFieldsValue({
          title: props.preset?.title || '',
          detail: props.preset?.detail || '',
          suggestion: props.preset?.suggestion || '',
          priority: props.preset?.priority || 2,
          owner_admin_id: props.preset?.owner_admin_id || 0,
          due_at: props.preset?.due_at ? dayjs(props.preset.due_at * 1000) : null,
          status: props.preset?.status ?? 0,
          result_note: '',
        });
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.record, props.preset]);

  const onFinish = async (values: any) => {
    setSaving(true);
    try {
      const dueAt = values.due_at ? dayjs(values.due_at).unix() : 0;
      const body: Record<string, any> = {
        id: props.record?.id || 0,
        source_type: source?.source_type || 'manual',
        audit_id: source?.audit_id || 0,
        check_id: source?.check_id || '',
        question_id: source?.question_id || 0,
        sample_id: source?.sample_id || 0,
        source_id: source?.source_id || 0,
        title: (values.title || '').trim(),
        detail: values.detail || '',
        suggestion: values.suggestion || '',
        priority: Number(values.priority) || 2,
        owner_admin_id: Number(values.owner_admin_id) || 0,
        due_at: dueAt,
        status: Number(values.status) ?? 0,
        result_note: values.result_note || '',
      };
      const res = await saveGeoAction(body);
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.common.saveFailed'));
        return;
      }
      message.success(res.msg || t('plugin.geo.common.saveSuccess'));
      props.onSaved();
      props.onClose();
    } finally {
      setSaving(false);
    }
  };

  const sourceLabel = (type: string) =>
    t(`plugin.geo.action.source.${type || 'manual'}`);

  return (
    <Drawer
      title={
        props.record
          ? t('plugin.geo.action.edit')
          : t('plugin.geo.action.add')
      }
      open={props.open}
      width={600}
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
      {source ? (
        <Descriptions
          size="small"
          column={2}
          style={{ marginBottom: 16 }}
          title={t('plugin.geo.action.sourceInfo')}
        >
          <Descriptions.Item label={t('plugin.geo.action.source_type')}>
            {sourceLabel(source.source_type)}
          </Descriptions.Item>
          {source.audit_id ? (
            <Descriptions.Item label={t('plugin.geo.action.audit_id')}>
              {source.audit_id}
            </Descriptions.Item>
          ) : null}
          {source.check_id ? (
            <Descriptions.Item label={t('plugin.geo.action.check_id')}>
              {source.check_id}
            </Descriptions.Item>
          ) : null}
          {source.question_id ? (
            <Descriptions.Item label={t('plugin.geo.action.question_id')}>
              {source.question_id}
            </Descriptions.Item>
          ) : null}
          {source.sample_id ? (
            <Descriptions.Item label={t('plugin.geo.action.sample_id')}>
              {source.sample_id}
            </Descriptions.Item>
          ) : null}
          {source.source_id ? (
            <Descriptions.Item label={t('plugin.geo.action.source_id')}>
              {source.source_id}
            </Descriptions.Item>
          ) : null}
        </Descriptions>
      ) : null}

      <Form form={form} layout="vertical" onFinish={onFinish}>
        <Form.Item
          name="title"
          label={t('plugin.geo.action.title')}
          rules={[{ required: true, max: 255 }]}
        >
          <Input.TextArea rows={2} maxLength={255} showCount />
        </Form.Item>
        <Form.Item name="detail" label={t('plugin.geo.action.detail')}>
          <Input.TextArea rows={4} maxLength={1000} showCount />
        </Form.Item>
        <Form.Item name="suggestion" label={t('plugin.geo.action.suggestion')}>
          <Input.TextArea rows={3} maxLength={1000} showCount />
        </Form.Item>
        <Space wrap size={16}>
          <Form.Item name="priority" label={t('plugin.geo.common.priority')}>
            <Select
              style={{ minWidth: 130 }}
              options={[
                { label: t('plugin.geo.question.priority.low'), value: 1 },
                { label: t('plugin.geo.question.priority.normal'), value: 2 },
                { label: t('plugin.geo.question.priority.high'), value: 3 },
              ]}
            />
          </Form.Item>
          <Form.Item name="status" label={t('plugin.geo.action.status')}>
            <Select
              style={{ minWidth: 130 }}
              options={[
                { label: t('plugin.geo.action.status.0'), value: 0 },
                { label: t('plugin.geo.action.status.1'), value: 1 },
                { label: t('plugin.geo.action.status.2'), value: 2 },
                { label: t('plugin.geo.action.status.3'), value: 3 },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="owner_admin_id"
            label={t('plugin.geo.common.owner_admin_id')}
          >
            <InputNumber min={0} style={{ minWidth: 130 }} />
          </Form.Item>
          <Form.Item name="due_at" label={t('plugin.geo.common.due_at')}>
            <DatePicker style={{ minWidth: 170 }} />
          </Form.Item>
        </Space>
        <Form.Item name="result_note" label={t('plugin.geo.action.result_note')}>
          <Input.TextArea rows={3} maxLength={1000} showCount />
        </Form.Item>
      </Form>
    </Drawer>
  );
};

export default ActionFormDrawer;
