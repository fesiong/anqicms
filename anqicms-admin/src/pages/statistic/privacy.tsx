import NewContainer from '@/components/NewContainer';
import {
  deleteStatisticVisitor,
  exportStatisticVisitor,
  previewStatisticVisitor,
} from '@/services/statistic';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  Space,
  Typography,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useState } from 'react';
import {
  buildVisitorLookupPayload,
  downloadJson,
  hasVisitorLookup,
} from './runtimeHelpers';

type VisitorPreview = {
  matched_events?: number;
  matched_identities?: number;
  matched_guestbooks?: number;
  matched_orders?: number;
};

// Self-service data subject requests (P3): preview -> export -> delete.
// Preview is read-only; deletion clears stat_event/stat_identity only.
const StatisticPrivacy: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [form] = Form.useForm();
  const [preview, setPreview] = useState<VisitorPreview | null>(null);
  const [busy, setBusy] = useState<'' | 'preview' | 'export' | 'delete'>('');

  const requireLookup = (): any | null => {
    const values = form.getFieldsValue(true);
    if (!hasVisitorLookup(values)) {
      message.warning(t('statistic.runtime.setting.visitor-required'));
      return null;
    }
    return buildVisitorLookupPayload(values);
  };

  const handlePreview = async () => {
    const payload = requireLookup();
    if (!payload) {
      return;
    }
    setBusy('preview');
    try {
      const res = await previewStatisticVisitor(payload);
      if (res?.code === 0) {
        setPreview(res?.data || {});
      } else {
        setPreview(null);
        message.error(
          res?.msg || t('statistic.runtime.privacy.preview-failed'),
        );
      }
    } catch (e) {
      console.log('preview statistic visitor failed', e);
      setPreview(null);
      message.error(t('statistic.runtime.privacy.preview-failed'));
    } finally {
      setBusy('');
    }
  };

  const handleExport = async () => {
    const payload = requireLookup();
    if (!payload) {
      return;
    }
    setBusy('export');
    try {
      const res = await exportStatisticVisitor(payload);
      if (res?.code === 0) {
        downloadJson(
          `statistic-visitor-${dayjs().format('YYYYMMDDHHmmss')}.json`,
          res?.data,
        );
        message.success(
          t('statistic.runtime.setting.visitor-export-success', undefined, {
            events: Number(res?.data?.total_events) || 0,
            identities: Number(res?.data?.total_identities) || 0,
          }),
        );
      } else {
        message.error(
          res?.msg || t('statistic.runtime.setting.visitor-export-failed'),
        );
      }
    } catch (e) {
      console.log('export statistic visitor failed', e);
      message.error(t('statistic.runtime.setting.visitor-export-failed'));
    } finally {
      setBusy('');
    }
  };

  const handleDelete = () => {
    const payload = requireLookup();
    if (!payload) {
      return;
    }
    if (
      !window.confirm(t('statistic.runtime.setting.visitor-delete-confirm'))
    ) {
      return;
    }
    setBusy('delete');
    deleteStatisticVisitor(payload)
      .then((res) => {
        if (res?.code === 0) {
          message.success(
            t('statistic.runtime.setting.visitor-delete-success', undefined, {
              events: Number(res?.data?.deleted_events) || 0,
              identities: Number(res?.data?.deleted_identities) || 0,
            }),
          );
          setPreview(null);
        } else {
          message.error(
            res?.msg || t('statistic.runtime.setting.visitor-delete-failed'),
          );
        }
      })
      .catch((e) => {
        console.log('delete statistic visitor failed', e);
        message.error(t('statistic.runtime.setting.visitor-delete-failed'));
      })
      .finally(() => setBusy(''));
  };

  return (
    <NewContainer onTabChange={() => setPreview(null)}>
      <Card style={{ marginBottom: 16 }}>
        <Typography.Title level={5} style={{ marginTop: 0 }}>
          {t('statistic.runtime.privacy.title')}
        </Typography.Title>
        <Alert
          type="info"
          showIcon
          message={t('statistic.runtime.privacy.hint')}
          style={{ marginBottom: 16 }}
        />
        <Form form={form} layout="vertical" style={{ maxWidth: 760 }}>
          <Space wrap size={12} align="start">
            <Form.Item
              name="visitor_id"
              label="visitor_id"
              style={{ marginBottom: 8 }}
            >
              <Input
                allowClear
                style={{ width: 220 }}
                placeholder={t('statistic.runtime.setting.visitor-placeholder')}
              />
            </Form.Item>
            <Form.Item
              name="session_id"
              label="session_id"
              style={{ marginBottom: 8 }}
            >
              <Input
                allowClear
                style={{ width: 220 }}
                placeholder={t('statistic.runtime.setting.visitor-placeholder')}
              />
            </Form.Item>
            <Form.Item name="phone" label="phone" style={{ marginBottom: 8 }}>
              <Input
                allowClear
                style={{ width: 220 }}
                placeholder={t('statistic.runtime.setting.visitor-placeholder')}
              />
            </Form.Item>
          </Space>
          <Space wrap>
            <Button
              type="primary"
              loading={busy === 'preview'}
              onClick={handlePreview}
            >
              {t('statistic.runtime.privacy.preview')}
            </Button>
            <Button loading={busy === 'export'} onClick={handleExport}>
              {t('statistic.runtime.setting.visitor-export')}
            </Button>
            <Button danger loading={busy === 'delete'} onClick={handleDelete}>
              {t('statistic.runtime.setting.visitor-delete')}
            </Button>
          </Space>
        </Form>
      </Card>
      {preview && (
        <Card>
          <Typography.Title level={5} style={{ marginTop: 0 }}>
            {t('statistic.runtime.privacy.preview-result')}
          </Typography.Title>
          <Descriptions column={2} bordered size="small">
            <Descriptions.Item label={t('statistic.runtime.privacy.matched-events')}>
              {Number(preview.matched_events) || 0}
            </Descriptions.Item>
            <Descriptions.Item label={t('statistic.runtime.privacy.matched-identities')}>
              {Number(preview.matched_identities) || 0}
            </Descriptions.Item>
            <Descriptions.Item label={t('statistic.runtime.privacy.matched-guestbooks')}>
              {Number(preview.matched_guestbooks) || 0}
            </Descriptions.Item>
            <Descriptions.Item label={t('statistic.runtime.privacy.matched-orders')}>
              {Number(preview.matched_orders) || 0}
            </Descriptions.Item>
          </Descriptions>
          <Alert
            type="warning"
            showIcon
            message={t('statistic.runtime.privacy.delete-scope')}
            style={{ marginTop: 16 }}
          />
        </Card>
      )}
    </NewContainer>
  );
};

export default StatisticPrivacy;
