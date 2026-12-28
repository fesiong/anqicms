import NewContainer from '@/components/NewContainer';
import {
  clearStatisticEvents,
  deleteStatisticVisitor,
  downloadStatisticGeoIP,
  exportStatisticVisitor,
  getStatisticGeoIPStatus,
  getStatisticSetting,
  importStatisticCdnLog,
  saveStatisticSetting,
} from '@/services/statistic';
import { DownloadOutlined, ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Spin,
  Switch,
  Typography,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import type { StatisticSetting } from './runtimeHelpers';
import {
  STATISTIC_GEO_IP_BACKENDS,
  STATISTIC_IP_MODES,
  STATISTIC_SETTING_DEFAULTS,
  buildStatisticSettingPayload,
  buildVisitorLookupPayload,
  downloadJson,
  hasVisitorLookup,
  normalizeStatisticSetting,
} from './runtimeHelpers';

const StatisticSettingPage: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [form] = Form.useForm<StatisticSetting>();
  const [visitorForm] = Form.useForm();
  const [loading, setLoading] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [clearing, setClearing] = useState<boolean>(false);
  const [visitorBusy, setVisitorBusy] = useState<'' | 'export' | 'delete'>('');
  // P3 CDN log import (preview -> commit).
  const [cdnFormat, setCdnFormat] = useState<string>('json');
  const [cdnContent, setCdnContent] = useState<string>('');
  const [cdnBusy, setCdnBusy] = useState<'' | 'preview' | 'commit'>('');
  const [cdnResult, setCdnResult] = useState<any>(null);
  const [geoStatus, setGeoStatus] = useState<any>(null);
  const [geoDownloading, setGeoDownloading] = useState<boolean>(false);
  const [selfExcluded, setSelfExcluded] = useState<boolean>(false);
  const openValue = Form.useWatch('open', form);
  const consentBannerValue = Form.useWatch('consent_banner', form);
  const reportMailValue = Form.useWatch('report_mail_enable', form);

  // "Exclude my visits" reads the _aq_ignore cookie of this browser (same
  // cookie the tracker checks). It is not a site setting, so it is never part
  // of the submitted form; toggling writes/clears the cookie directly.
  const readSelfExcluded = (): boolean => {
    try {
      return document.cookie.split('; ').some((part) => {
        const idx = part.indexOf('=');
        if (idx <= 0) {
          return false;
        }
        return (
          decodeURIComponent(part.slice(0, idx)) === '_aq_ignore' &&
          decodeURIComponent(part.slice(idx + 1)) === '1'
        );
      });
    } catch (e) {
      return false;
    }
  };

  const toggleSelfExcluded = (checked: boolean) => {
    try {
      let cookie = `_aq_ignore=${checked ? '1' : ''}; path=/; max-age=${
        checked ? 31536000 : 0
      }; SameSite=Lax`;
      if (window.location.protocol === 'https:') {
        cookie += '; Secure';
      }
      document.cookie = cookie;
      setSelfExcluded(checked);
      message.success(
        checked
          ? t('statistic.runtime.setting.self-exclude-on')
          : t('statistic.runtime.setting.self-exclude-off'),
      );
    } catch (e) {
      console.log('toggle self exclude failed', e);
      message.error(t('statistic.runtime.request-failed'));
    }
  };

  useEffect(() => {
    setSelfExcluded(readSelfExcluded());
  }, []);

  const loadSetting = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getStatisticSetting();
      if (res?.code !== 0) {
        message.error(
          res?.msg || t('statistic.runtime.setting.load-failed'),
        );
        return;
      }
      form.setFieldsValue(normalizeStatisticSetting(res?.data));
    } catch (e) {
      console.log('load statistic setting failed', e);
      message.error(t('statistic.runtime.setting.load-failed'));
    } finally {
      setLoading(false);
    }
  }, [intl]);

  const loadGeoStatus = useCallback(async () => {
    try {
      const res = await getStatisticGeoIPStatus();
      if (res?.code === 0) {
        setGeoStatus(res?.data || null);
      }
    } catch (e) {
      console.log('load geoip status failed', e);
    }
  }, []);

  useEffect(() => {
    loadSetting();
    loadGeoStatus();
  }, []);

  // Always submits all 11 fields; the form is standalone (not tab-conditional),
  // and getFieldsValue(true) also covers fields not yet touched.
  const handleFinish = async (values: any) => {
    const payload = buildStatisticSettingPayload({
      ...form.getFieldsValue(true),
      ...values,
    });
    setSaving(true);
    try {
      const res = await saveStatisticSetting(payload);
      if (res?.code === 0) {
        message.success(t('statistic.runtime.setting.saved'));
        form.setFieldsValue(normalizeStatisticSetting(res?.data || payload));
        loadGeoStatus();
      } else {
        message.error(
          res?.msg || t('statistic.runtime.setting.save-failed'),
        );
      }
    } catch (e) {
      console.log('save statistic setting failed', e);
      message.error(t('statistic.runtime.setting.save-failed'));
    } finally {
      setSaving(false);
    }
  };

  const ipModeOptions = STATISTIC_IP_MODES.map((mode) => ({
    value: mode,
    label: t(`statistic.runtime.setting.ip-mode.${mode}`, mode),
  }));

  const geoBackendOptions = STATISTIC_GEO_IP_BACKENDS.map((backend) => ({
    value: backend,
    label: t(
      `statistic.runtime.setting.geo-ip-backend.${backend || 'off'}`,
      backend || 'off',
    ),
  }));

  const handleGeoDownload = async (force: boolean) => {
    setGeoDownloading(true);
    try {
      const res = await downloadStatisticGeoIP(force ? { force: true } : {});
      if (res?.code === 0) {
        const size = Number(res?.data?.size || 0) / 1048576;
        message.success(
          intl.formatMessage(
            { id: 'statistic.runtime.setting.geo-ip-download-success' },
            { size: size.toFixed(1) },
          ),
        );
      } else {
        message.error(
          res?.msg || t('statistic.runtime.setting.geo-ip-download-failed'),
        );
      }
    } catch (e) {
      console.log('download geoip failed', e);
      message.error(t('statistic.runtime.setting.geo-ip-download-failed'));
    } finally {
      setGeoDownloading(false);
      loadGeoStatus();
    }
  };

  const handleClearEvents = () => {
    Modal.confirm({
      title: t('statistic.runtime.setting.clear-events-confirm'),
      okText: t('statistic.runtime.confirm'),
      cancelText: t('statistic.runtime.cancel'),
      okButtonProps: { danger: true },
      onOk: async () => {
        setClearing(true);
        try {
          const res = await clearStatisticEvents();
          if (res?.code === 0) {
            message.success(
              t('statistic.runtime.setting.clear-events-done', undefined, {
                count: Number(res?.data?.deleted_events) || 0,
              }),
            );
          } else {
            message.error(
              res?.msg ||
                t('statistic.runtime.setting.clear-events-failed'),
            );
          }
        } catch (e) {
          console.log('clear statistic events failed', e);
          message.error(t('statistic.runtime.setting.clear-events-failed'));
        } finally {
          setClearing(false);
        }
      },
    });
  };

  const readVisitorPayload = () => {
    const payload = buildVisitorLookupPayload(visitorForm.getFieldsValue());
    if (!hasVisitorLookup(payload)) {
      message.warning(t('statistic.runtime.setting.visitor-required'));
      return null;
    }
    return payload;
  };

  const handleVisitorExport = async () => {
    const payload = readVisitorPayload();
    if (!payload) {
      return;
    }
    setVisitorBusy('export');
    try {
      const res = await exportStatisticVisitor(payload);
      if (res?.code !== 0) {
        message.error(
          res?.msg || t('statistic.runtime.setting.visitor-export-failed'),
        );
        return;
      }
      const data = res?.data || {};
      const events =
        data?.total_events !== undefined
          ? Number(data.total_events) || 0
          : Array.isArray(data?.events)
            ? data.events.length
            : 0;
      const identities =
        data?.total_identities !== undefined
          ? Number(data.total_identities) || 0
          : Array.isArray(data?.identities)
            ? data.identities.length
            : 0;
      downloadJson(
        `statistic-visitor-${dayjs().format('YYYYMMDDHHmmss')}.json`,
        data,
      );
      message.success(
        t('statistic.runtime.setting.visitor-export-success', undefined, {
          events,
          identities,
        }),
      );
    } catch (e) {
      console.log('export statistic visitor failed', e);
      message.error(t('statistic.runtime.setting.visitor-export-failed'));
    } finally {
      setVisitorBusy('');
    }
  };

  const handleVisitorDelete = () => {
    const payload = readVisitorPayload();
    if (!payload) {
      return;
    }
    Modal.confirm({
      title: t('statistic.runtime.setting.visitor-delete-confirm'),
      okText: t('statistic.runtime.setting.visitor-delete'),
      cancelText: t('statistic.runtime.cancel'),
      okButtonProps: { danger: true },
      onOk: async () => {
        setVisitorBusy('delete');
        try {
          const res = await deleteStatisticVisitor(payload);
          if (res?.code === 0) {
            message.success(
              t('statistic.runtime.setting.visitor-delete-success', undefined, {
                events: Number(res?.data?.deleted_events) || 0,
                identities: Number(res?.data?.deleted_identities) || 0,
              }),
            );
          } else {
            message.error(
              res?.msg ||
                t('statistic.runtime.setting.visitor-delete-failed'),
            );
          }
        } catch (e) {
          console.log('delete statistic visitor failed', e);
          message.error(t('statistic.runtime.setting.visitor-delete-failed'));
        } finally {
          setVisitorBusy('');
        }
      },
    });
  };

  // P3 CDN log import: preview=true only counts, false writes (idempotent by event_id).
  const handleCdnImport = async (preview: boolean) => {
    if (!cdnContent.trim()) {
      message.warning(t('statistic.runtime.setting.cdn-content-placeholder'));
      return;
    }
    setCdnBusy(preview ? 'preview' : 'commit');
    try {
      const res = await importStatisticCdnLog({
        format: cdnFormat,
        preview,
        content: cdnContent,
      });
      if (res?.code === 0) {
        setCdnResult(res?.data || null);
        if (!preview) {
          message.success(t('statistic.runtime.setting.cdn-import'));
        }
      } else {
        message.error(res?.msg || t('statistic.runtime.request-failed'));
      }
    } catch (e) {
      console.log('import cdn log failed', e);
      message.error(t('statistic.runtime.request-failed'));
    } finally {
      setCdnBusy('');
    }
  };

  return (
    <NewContainer onTabChange={() => loadSetting()}>
      <Card style={{ marginBottom: 16 }}>
        <Space direction="vertical" size={8}>
          <Space size={12}>
            <Typography.Text strong>
              {t('statistic.runtime.setting.self-exclude')}
            </Typography.Text>
            <Switch
              checked={selfExcluded}
              onChange={toggleSelfExcluded}
              checkedChildren={t('statistic.runtime.setting.self-exclude-yes')}
              unCheckedChildren={t('statistic.runtime.setting.self-exclude-no')}
            />
          </Space>
          <Typography.Text type="secondary">
            {t('statistic.runtime.setting.self-exclude-hint')}
          </Typography.Text>
        </Space>
      </Card>
      <Card>
        <Spin spinning={loading}>
          <Alert
            type="info"
            showIcon
            message={t('statistic.runtime.setting.html-cache-hint')}
            style={{ marginBottom: 16 }}
          />
          <Form<StatisticSetting>
            form={form}
            layout="vertical"
            initialValues={STATISTIC_SETTING_DEFAULTS}
            onFinish={handleFinish}
            style={{ maxWidth: 760 }}
          >
            <Typography.Title level={5} style={{ marginTop: 0 }}>
              {t('statistic.runtime.setting.collection')}
            </Typography.Title>

            <Form.Item
              name="open"
              valuePropName="checked"
              label={t('statistic.runtime.setting.open')}
              extra={t('statistic.runtime.setting.open-hint')}
            >
              <Switch />
            </Form.Item>
            {openValue === false && (
              <Alert
                type="warning"
                showIcon
                message={t('statistic.runtime.setting.open-off-warning')}
                style={{ marginBottom: 16 }}
              />
            )}

            <Form.Item
              name="require_consent"
              valuePropName="checked"
              label={t('statistic.runtime.setting.require-consent')}
              extra={t('statistic.runtime.setting.require-consent-hint')}
            >
              <Switch />
            </Form.Item>

            <Form.Item
              name="require_cookie_consent"
              valuePropName="checked"
              label={t('statistic.runtime.setting.require-cookie-consent')}
              extra={t('statistic.runtime.setting.require-cookie-consent-hint')}
            >
              <Switch />
            </Form.Item>

            <Form.Item
              name="respect_gpc"
              valuePropName="checked"
              label={t('statistic.runtime.setting.respect-gpc')}
              extra={t('statistic.runtime.setting.respect-gpc-hint')}
            >
              <Switch />
            </Form.Item>

            <Form.Item
              name="bot_filter"
              valuePropName="checked"
              label={t('statistic.runtime.setting.bot-filter')}
              extra={t('statistic.runtime.setting.bot-filter-hint')}
            >
              <Switch />
            </Form.Item>

            <Typography.Title level={5} style={{ marginTop: 24 }}>
              {t('statistic.runtime.setting.privacy')}
            </Typography.Title>

            <Form.Item
              name="ip_mode"
              label={t('statistic.runtime.setting.ip-mode')}
              extra={t('statistic.runtime.setting.ip-mode-hint')}
            >
              <Select options={ipModeOptions} style={{ maxWidth: 280 }} />
            </Form.Item>

            <Form.Item
              name="retention_days"
              label={t('statistic.runtime.setting.retention-days')}
              extra={t('statistic.runtime.setting.retention-days-hint')}
            >
              <InputNumber
                min={1}
                max={365}
                precision={0}
                style={{ width: 180 }}
              />
            </Form.Item>

            <Form.Item
              name="consent_banner"
              valuePropName="checked"
              label={t('statistic.runtime.setting.consent-banner')}
              extra={t('statistic.runtime.setting.consent-banner-hint')}
            >
              <Switch />
            </Form.Item>

            <Form.Item
              name="consent_banner_text"
              label={t('statistic.runtime.setting.consent-banner-text')}
              extra={t('statistic.runtime.setting.consent-banner-text-hint')}
            >
              <Input
                maxLength={200}
                showCount
                disabled={!consentBannerValue}
                placeholder={t(
                  'statistic.runtime.setting.consent-banner-text-placeholder',
                )}
                style={{ maxWidth: 560 }}
              />
            </Form.Item>

            {/* P3 full banner management: title / buttons / policy link / position */}
            <Form.Item
              name="consent_banner_title"
              label={t('statistic.runtime.setting.consent-banner-title')}
              extra={t('statistic.runtime.setting.consent-banner-title-hint')}
            >
              <Input
                maxLength={100}
                disabled={!consentBannerValue}
                style={{ maxWidth: 560 }}
              />
            </Form.Item>
            <Space wrap size={12} align="start">
              <Form.Item
                name="consent_banner_accept_text"
                label={t('statistic.runtime.setting.consent-banner-accept')}
                style={{ marginBottom: 16 }}
              >
                <Input maxLength={24} disabled={!consentBannerValue} style={{ width: 180 }} />
              </Form.Item>
              <Form.Item
                name="consent_banner_deny_text"
                label={t('statistic.runtime.setting.consent-banner-deny')}
                style={{ marginBottom: 16 }}
              >
                <Input maxLength={24} disabled={!consentBannerValue} style={{ width: 180 }} />
              </Form.Item>
              <Form.Item
                name="consent_banner_position"
                label={t('statistic.runtime.setting.consent-banner-position')}
                style={{ marginBottom: 16 }}
              >
                <Select
                  disabled={!consentBannerValue}
                  style={{ width: 140 }}
                  options={[
                    {
                      value: 'bottom',
                      label: t(
                        'statistic.runtime.setting.consent-banner-position-bottom',
                      ),
                    },
                    {
                      value: 'top',
                      label: t(
                        'statistic.runtime.setting.consent-banner-position-top',
                      ),
                    },
                  ]}
                />
              </Form.Item>
            </Space>
            <Space wrap size={12} align="start">
              <Form.Item
                name="consent_banner_policy_url"
                label={t('statistic.runtime.setting.consent-banner-policy-url')}
                style={{ marginBottom: 16 }}
              >
                <Input
                  maxLength={500}
                  disabled={!consentBannerValue}
                  style={{ width: 340 }}
                  placeholder="https://"
                />
              </Form.Item>
              <Form.Item
                name="consent_banner_policy_text"
                label={t('statistic.runtime.setting.consent-banner-policy-text')}
                style={{ marginBottom: 16 }}
              >
                <Input maxLength={40} disabled={!consentBannerValue} style={{ width: 180 }} />
              </Form.Item>
            </Space>

            {/* P3 cross-domain linker */}
            <Typography.Title level={5} style={{ marginTop: 24 }}>
              {t('statistic.runtime.setting.linker-domains')}
            </Typography.Title>
            <Form.Item
              name="linker_domains"
              label={t('statistic.runtime.setting.linker-domains')}
              extra={t('statistic.runtime.setting.linker-domains-hint')}
            >
              <Select
                mode="tags"
                tokenSeparators={[',', ' ']}
                maxCount={10}
                open={false}
                style={{ maxWidth: 560 }}
              />
            </Form.Item>
            <Form.Item
              name="cookie_domain"
              label={t('statistic.runtime.setting.cookie-domain')}
              extra={t('statistic.runtime.setting.cookie-domain-hint')}
            >
              <Input style={{ maxWidth: 560 }} placeholder=".example.com" />
            </Form.Item>

            {/* P3 scheduled email report */}
            <Typography.Title level={5} style={{ marginTop: 24 }}>
              {t('statistic.runtime.setting.report-mail')}
            </Typography.Title>
            <Form.Item
              name="report_mail_enable"
              valuePropName="checked"
              label={t('statistic.runtime.setting.report-mail')}
              extra={t('statistic.runtime.setting.report-mail-hint')}
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="report_mail_weekly"
              valuePropName="checked"
              label={t('statistic.runtime.setting.report-mail-weekly')}
            >
              <Switch disabled={!reportMailValue} />
            </Form.Item>

            <Typography.Title level={5} style={{ marginTop: 24 }}>
              {t('statistic.runtime.setting.geo-ip')}
            </Typography.Title>

            <Form.Item
              name="geo_ip_backend"
              label={t('statistic.runtime.setting.geo-ip-backend')}
              extra={t('statistic.runtime.setting.geo-ip-backend-hint')}
            >
              <Select options={geoBackendOptions} style={{ maxWidth: 280 }} />
            </Form.Item>

            <Form.Item
              name="geo_ip_path"
              label={t('statistic.runtime.setting.geo-ip-path')}
              extra={t('statistic.runtime.setting.geo-ip-path-hint')}
            >
              <Input
                placeholder={t(
                  'statistic.runtime.setting.geo-ip-path-placeholder',
                )}
                style={{ maxWidth: 560 }}
              />
            </Form.Item>

            <Space direction="vertical" size={8} style={{ marginBottom: 16 }}>
              <Typography.Text type="secondary">
                {geoStatus?.downloading || geoDownloading
                  ? t('statistic.runtime.setting.geo-ip-status-downloading')
                  : geoStatus?.available
                    ? intl.formatMessage(
                        { id: 'statistic.runtime.setting.geo-ip-status-ready' },
                        {
                          size: (
                            Number(geoStatus.size || 0) / 1048576
                          ).toFixed(1),
                        },
                      )
                    : t('statistic.runtime.setting.geo-ip-status-missing')}
              </Typography.Text>
              <Space>
                <Button
                  icon={<DownloadOutlined />}
                  loading={geoDownloading}
                  disabled={geoDownloading || geoStatus?.downloading}
                  onClick={() => handleGeoDownload(false)}
                >
                  {t('statistic.runtime.setting.geo-ip-download')}
                </Button>
                {geoStatus?.available && (
                  <Button
                    loading={geoDownloading}
                    disabled={geoDownloading || geoStatus?.downloading}
                    onClick={() => handleGeoDownload(true)}
                  >
                    {t('statistic.runtime.setting.geo-ip-update')}
                  </Button>
                )}
              </Space>
            </Space>

            <Form.Item style={{ marginBottom: 0 }}>
              <Space>
                <Button type="primary" htmlType="submit" loading={saving}>
                  {t('statistic.runtime.setting.save')}
                </Button>
                <Button
                  icon={<ReloadOutlined />}
                  disabled={saving || loading}
                  onClick={() => loadSetting()}
                >
                  {t('statistic.runtime.refresh')}
                </Button>
              </Space>
            </Form.Item>
          </Form>
        </Spin>
      </Card>
      <Card style={{ marginTop: 16 }}>
        <Typography.Title level={5} style={{ marginTop: 0 }}>
          {t('statistic.runtime.setting.privacy-ops')}
        </Typography.Title>
        <Space direction="vertical" size={24} style={{ width: '100%' }}>
          <Space direction="vertical" size={8} style={{ width: '100%' }}>
            <Typography.Text strong>
              {t('statistic.runtime.setting.clear-events')}
            </Typography.Text>
            <Alert
              type="warning"
              showIcon
              message={t('statistic.runtime.setting.clear-events-hint')}
            />
            <div>
              <Button danger loading={clearing} onClick={handleClearEvents}>
                {t('statistic.runtime.setting.clear-events')}
              </Button>
            </div>
          </Space>

          <Space direction="vertical" size={8} style={{ width: '100%' }}>
            <Typography.Text strong>
              {t('statistic.runtime.setting.visitor-export-title')}
            </Typography.Text>
            <Typography.Text type="secondary">
              {t('statistic.runtime.setting.visitor-export-hint')}
            </Typography.Text>
            <Form
              form={visitorForm}
              layout="vertical"
              style={{ maxWidth: 760 }}
            >
              <Space wrap size={12} align="start">
                <Form.Item
                  name="visitor_id"
                  label="visitor_id"
                  style={{ marginBottom: 8 }}
                >
                  <Input
                    allowClear
                    style={{ width: 200 }}
                    placeholder={t(
                      'statistic.runtime.setting.visitor-placeholder',
                    )}
                  />
                </Form.Item>
                <Form.Item
                  name="session_id"
                  label="session_id"
                  style={{ marginBottom: 8 }}
                >
                  <Input
                    allowClear
                    style={{ width: 200 }}
                    placeholder={t(
                      'statistic.runtime.setting.visitor-placeholder',
                    )}
                  />
                </Form.Item>
                <Form.Item
                  name="phone"
                  label={t('statistic.runtime.setting.phone')}
                  style={{ marginBottom: 8 }}
                >
                  <Input
                    allowClear
                    style={{ width: 200 }}
                    placeholder={t(
                      'statistic.runtime.setting.visitor-placeholder',
                    )}
                  />
                </Form.Item>
              </Space>
              <Space wrap size={12}>
                <Button
                  type="primary"
                  loading={visitorBusy === 'export'}
                  disabled={!!visitorBusy}
                  onClick={handleVisitorExport}
                >
                  {t('statistic.runtime.setting.visitor-export')}
                </Button>
                <Button
                  danger
                  loading={visitorBusy === 'delete'}
                  disabled={!!visitorBusy}
                  onClick={handleVisitorDelete}
                >
                  {t('statistic.runtime.setting.visitor-delete')}
                </Button>
              </Space>
            </Form>
          </Space>
        </Space>
      </Card>
      {/* P3: CDN log import (backfill cache-hit pageviews) */}
      <Card style={{ marginTop: 16 }}>
        <Typography.Title level={5} style={{ marginTop: 0 }}>
          {t('statistic.runtime.setting.cdn-import')}
        </Typography.Title>
        <Space direction="vertical" size={12} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message={t('statistic.runtime.setting.cdn-import-hint')}
          />
          <Space wrap>
            <Select
              value={cdnFormat}
              style={{ width: 160 }}
              onChange={(v) => setCdnFormat(v)}
              options={[
                { value: 'json', label: 'JSON' },
                { value: 'combined', label: 'combined' },
              ]}
            />
            <span>{t('statistic.runtime.setting.cdn-format')}</span>
          </Space>
          <Input.TextArea
            rows={6}
            value={cdnContent}
            onChange={(e) => setCdnContent(e.target.value)}
            placeholder={t('statistic.runtime.setting.cdn-content-placeholder')}
          />
          <Space>
            <Button
              loading={cdnBusy === 'preview'}
              disabled={!!cdnBusy || !cdnContent.trim()}
              onClick={() => handleCdnImport(true)}
            >
              {t('statistic.runtime.setting.cdn-preview')}
            </Button>
            <Button
              type="primary"
              loading={cdnBusy === 'commit'}
              disabled={!!cdnBusy || !cdnContent.trim()}
              onClick={() => handleCdnImport(false)}
            >
              {t('statistic.runtime.setting.cdn-commit')}
            </Button>
          </Space>
          {cdnResult && (
            <Alert
              type={cdnResult.failed > 0 ? 'warning' : 'success'}
              showIcon
              message={intl.formatMessage(
                { id: 'statistic.runtime.setting.cdn-result' },
                {
                  parsed: Number(cdnResult.parsed) || 0,
                  imported: Number(cdnResult.imported) || 0,
                  duplicates: Number(cdnResult.duplicates) || 0,
                  skipped: Number(cdnResult.skipped) || 0,
                  failed: Number(cdnResult.failed) || 0,
                },
              )}
            />
          )}
        </Space>
      </Card>
    </NewContainer>
  );
};

export default StatisticSettingPage;
