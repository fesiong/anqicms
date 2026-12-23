import {
  getGeoMonitorSetting,
  saveGeoMonitorSetting,
  type GeoMonitorSetting,
  type GeoPlatform,
} from '@/services';
import { useIntl } from '@umijs/max';
import {
  AutoComplete,
  Button,
  Card,
  Divider,
  Form,
  Input,
  InputNumber,
  message,
  Select,
  Space,
  Switch,
  Tag,
  Tooltip,
} from 'antd';
import React, { useEffect, useState } from 'react';

export type MonitorSettingFormProps = {
  onSaved?: () => void;
};

const LOCALE_PRESETS = [
  { value: 'zh-CN', label: 'zh-CN（简体中文）' },
  { value: 'zh-TW', label: 'zh-TW（繁体中文）' },
  { value: 'en-US', label: 'en-US（English）' },
  { value: 'en-GB', label: 'en-GB（English UK）' },
  { value: 'ja-JP', label: 'ja-JP（日本語）' },
  { value: 'ko-KR', label: 'ko-KR（한국어）' },
  { value: 'ru-RU', label: 'ru-RU（Русский）' },
  { value: 'de-DE', label: 'de-DE（Deutsch）' },
  { value: 'fr-FR', label: 'fr-FR（Français）' },
  { value: 'es-ES', label: 'es-ES（Español）' },
  { value: 'pt-BR', label: 'pt-BR（Português）' },
  { value: 'ar-SA', label: 'ar-SA（العربية）' },
];

const MonitorSettingForm: React.FC<MonitorSettingFormProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [open, setOpen] = useState<boolean>(false);
  const [brandNames, setBrandNames] = useState<string[]>([]);
  const [competitorNames, setCompetitorNames] = useState<string[]>([]);
  const [ownedDomains, setOwnedDomains] = useState<string[]>([]);
  const [platforms, setPlatforms] = useState<GeoPlatform[]>([]);
  const [defaultLocale, setDefaultLocale] = useState<string>('zh-CN');
  const [defaultRegion, setDefaultRegion] = useState<string>('');
  const [minSampleN, setMinSampleN] = useState<number>(3);
  const [effectiveBrands, setEffectiveBrands] = useState<string[]>([]);
  const [effectiveDomains, setEffectiveDomains] = useState<string[]>([]);
  const [newKey, setNewKey] = useState<string>('');
  const [newLabel, setNewLabel] = useState<string>('');

  const load = async () => {
    setLoading(true);
    try {
      const res = await getGeoMonitorSetting();
      const data: GeoMonitorSetting = res.data || ({} as GeoMonitorSetting);
      setOpen(!!data.open);
      setBrandNames(data.brand_names || []);
      setCompetitorNames(data.competitor_names || []);
      setOwnedDomains(data.owned_domains || []);
      setPlatforms(data.platforms || []);
      setDefaultLocale(data.default_locale || 'zh-CN');
      setDefaultRegion(data.default_region || '');
      setMinSampleN(data.min_sample_n || 3);
      setEffectiveBrands(data.effective_brand_names || []);
      setEffectiveDomains(data.effective_owned_domains || []);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
  }, []);

  const updatePlatform = (index: number, patch: Partial<GeoPlatform>) => {
    setPlatforms((prev) =>
      prev.map((p, i) => (i === index ? { ...p, ...patch } : p)),
    );
  };

  const removePlatform = (index: number) => {
    setPlatforms((prev) => prev.filter((_, i) => i !== index));
  };

  const addPlatform = () => {
    const key = newKey.trim();
    const label = newLabel.trim();
    if (!key || !label) {
      message.warning(t('plugin.geo.monitor.platforms.addHint'));
      return;
    }
    if (platforms.some((p) => p.key === key)) {
      message.warning(t('plugin.geo.monitor.platforms.duplicate'));
      return;
    }
    setPlatforms((prev) => [...prev, { key, label, enabled: true }]);
    setNewKey('');
    setNewLabel('');
  };

  const onSave = async () => {
    setSaving(true);
    try {
      const body = {
        open,
        brand_names: brandNames,
        competitor_names: competitorNames,
        owned_domains: ownedDomains,
        platforms,
        default_locale: defaultLocale,
        default_region: defaultRegion,
        min_sample_n: minSampleN,
      };
      const res = await saveGeoMonitorSetting(body);
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.monitor.saveFailed'));
        return;
      }
      message.success(res.msg || t('plugin.geo.monitor.saveSuccess'));
      props.onSaved?.();
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="mt-normal">
      <Card size="small" loading={loading} title={t('plugin.geo.monitor.title')}>
      <Form layout="vertical" loading={loading}>
        <Form.Item label={t('plugin.geo.monitor.open')}>
          <Switch checked={open} onChange={setOpen} />
        </Form.Item>

        <Form.Item
          label={t('plugin.geo.monitor.brand_names')}
          extra={
            effectiveBrands.length > 0
              ? t('plugin.geo.monitor.effective_brands') +
                '：' +
                effectiveBrands.join('、')
              : undefined
          }
        >
          <Select
            mode="tags"
            value={brandNames}
            onChange={setBrandNames}
            placeholder={t('plugin.geo.monitor.brand_names.placeholder')}
            tokenSeparators={[',', '，']}
          />
        </Form.Item>

        <Form.Item label={t('plugin.geo.monitor.competitor_names')}>
          <Select
            mode="tags"
            value={competitorNames}
            onChange={setCompetitorNames}
            placeholder={t('plugin.geo.monitor.competitor_names.placeholder')}
            tokenSeparators={[',', '，']}
          />
        </Form.Item>

        <Form.Item
          label={t('plugin.geo.monitor.owned_domains')}
          extra={
            effectiveDomains.length > 0
              ? t('plugin.geo.monitor.effective_domains') +
                '：' +
                effectiveDomains.join('、')
              : undefined
          }
        >
          <Select
            mode="tags"
            value={ownedDomains}
            onChange={setOwnedDomains}
            placeholder={t('plugin.geo.monitor.owned_domains.placeholder')}
            tokenSeparators={[',', '，']}
          />
        </Form.Item>

        <Divider orientation="left">{t('plugin.geo.monitor.platforms')}</Divider>
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          {platforms.map((p, index) => (
            <Space key={p.key} align="center" wrap>
              <Tag>{p.key}</Tag>
              <Input
                value={p.label}
                style={{ width: 180 }}
                onChange={(e) => updatePlatform(index, { label: e.target.value })}
              />
              <Tooltip title={t('plugin.geo.monitor.platforms.enabledHint')}>
                <Switch
                  checked={p.enabled}
                  onChange={(checked) => updatePlatform(index, { enabled: checked })}
                />
              </Tooltip>
              <Button
                size="small"
                danger
                onClick={() => removePlatform(index)}
                disabled={!p.enabled}
              >
                {t('plugin.geo.monitor.platforms.remove')}
              </Button>
            </Space>
          ))}
          <Space wrap>
            <Input
              value={newKey}
              style={{ width: 150 }}
              placeholder={t('plugin.geo.monitor.platforms.key')}
              onChange={(e) => setNewKey(e.target.value)}
            />
            <Input
              value={newLabel}
              style={{ width: 180 }}
              placeholder={t('plugin.geo.monitor.platforms.label')}
              onChange={(e) => setNewLabel(e.target.value)}
            />
            <Button type="dashed" onClick={addPlatform}>
              {t('plugin.geo.monitor.platforms.add')}
            </Button>
          </Space>
        </Space>

        <Divider orientation="left">{t('plugin.geo.monitor.section.advanced')}</Divider>
        <Space wrap size={16}>
          <Form.Item label={t('plugin.geo.monitor.default_locale')} style={{ marginBottom: 0 }}>
            <AutoComplete
              value={defaultLocale}
              style={{ width: 180 }}
              options={LOCALE_PRESETS}
              placeholder="zh-CN"
              filterOption={(inputValue, option) =>
                `${option?.value || ''} ${option?.label || ''}`
                  .toLowerCase()
                  .includes(inputValue.toLowerCase())
              }
              onChange={(v) => setDefaultLocale(v)}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.monitor.default_region')} style={{ marginBottom: 0 }}>
            <Input
              value={defaultRegion}
              style={{ width: 140 }}
              onChange={(e) => setDefaultRegion(e.target.value)}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.monitor.min_sample_n')} style={{ marginBottom: 0 }}>
            <InputNumber
              min={1}
              max={100}
              value={minSampleN}
              onChange={(v) => setMinSampleN(v ?? 3)}
            />
          </Form.Item>
        </Space>
      </Form>
      <div style={{ marginTop: 16 }}>
        <Button type="primary" loading={saving} onClick={onSave}>
          {t('plugin.geo.monitor.save')}
        </Button>
      </div>
      </Card>
    </div>
  );
};

export default MonitorSettingForm;
