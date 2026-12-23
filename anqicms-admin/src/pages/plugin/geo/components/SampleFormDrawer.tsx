import {
  analyzeGeoSample,
  getGeoMonitorSetting,
  getGeoQuestions,
  getGeoSampleDetail,
  saveGeoSample,
  uploadAttachment,
  type GeoAnalyzeCitation,
  type GeoSampleDetail,
  type GeoSampleScreenshot,
} from '@/services';
import { GEO_SEARCH_MODES, isSafeHttpUrl } from '../utils';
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
  Switch,
  Tag,
  Upload,
} from 'antd';
import type { UploadFile } from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useState } from 'react';
import LocaleAutoComplete from './LocaleAutoComplete';

export type SampleFormDrawerProps = {
  open: boolean;
  sampleId: number | null;
  onClose: () => void;
  onSaved: () => void;
};

interface CitationRow {
  url: string;
  title: string;
}

const MAX_SCREENSHOTS = 5;
const MAX_SCREENSHOT_BYTES = 5 * 1024 * 1024;

const SampleFormDrawer: React.FC<SampleFormDrawerProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [analyzing, setAnalyzing] = useState<boolean>(false);
  const [questionOptions, setQuestionOptions] = useState<
    { label: string; value: number }[]
  >([]);
  const [platformOptions, setPlatformOptions] = useState<
    { label: string; value: string; disabled?: boolean }[]
  >([]);

  const [questionId, setQuestionId] = useState<number | undefined>(undefined);
  const [platform, setPlatform] = useState<string>('');
  const [modelName, setModelName] = useState<string>('');
  const [searchMode, setSearchMode] = useState<string>('unknown');
  const [locale, setLocale] = useState<string>('zh-CN');
  const [region, setRegion] = useState<string>('');
  const [queryVariant, setQueryVariant] = useState<string>('');
  const [sampledAt, setSampledAt] = useState<dayjs.Dayjs>(dayjs());
  const [answerText, setAnswerText] = useState<string>('');
  const [citations, setCitations] = useState<CitationRow[]>([]);
  const [screenshotIds, setScreenshotIds] = useState<number[]>([]);
  const [screenshots, setScreenshots] = useState<GeoSampleScreenshot[]>([]);
  const [observable, setObservable] = useState<boolean>(false);
  const [brandMentioned, setBrandMentioned] = useState<number>(2);
  const [level, setLevel] = useState<number>(9);
  const [sentiment, setSentiment] = useState<number>(9);
  const [accuracy, setAccuracy] = useState<number>(0);
  const [competitors, setCompetitors] = useState<string[]>([]);
  const [externalKey, setExternalKey] = useState<string>('');
  const [notes, setNotes] = useState<string>('');
  const [confirmMode, setConfirmMode] = useState<'default' | 'yes' | 'no'>(
    'default',
  );

  const loadMeta = async () => {
    try {
      const [qRes, pRes] = await Promise.all([
        getGeoQuestions({ current: 1, pageSize: 100 }),
        getGeoMonitorSetting(),
      ]);
      const questions = (qRes.data || []) as any[];
      setQuestionOptions(
        questions.map((q) => ({ label: q.question, value: q.id })),
      );
      const platforms = (pRes.data?.platforms || []) as any[];
      setPlatformOptions(
        platforms.map((p) => ({
          label: p.label || p.key,
          value: p.key,
          disabled: !p.enabled,
        })),
      );
    } catch {
      // 元数据加载失败不阻断表单，列表会在保存时由后端校验。
    }
  };

  const loadDetail = async (id: number) => {
    setLoading(true);
    try {
      const res = await getGeoSampleDetail(id);
      const detail = (res.data || {}) as GeoSampleDetail;
      setQuestionId(detail.question_id || undefined);
      setPlatform(detail.platform);
      setModelName(detail.model_name || '');
      setSearchMode(detail.search_mode || 'unknown');
      setLocale(detail.locale || 'zh-CN');
      setRegion(detail.region || '');
      setQueryVariant(detail.query_variant || '');
      setSampledAt(detail.sampled_at ? dayjs(detail.sampled_at * 1000) : dayjs());
      setAnswerText(detail.answer_text || '');
      setCitations(
        (detail.citations || []).map((c) => ({ url: c.url, title: c.title || '' })),
      );
      setScreenshotIds(detail.screenshot_ids || []);
      setScreenshots(detail.screenshots || []);
      setObservable(detail.citation_observable);
      setBrandMentioned(detail.brand_mentioned);
      setLevel(detail.recommendation_level);
      setSentiment(detail.sentiment);
      setAccuracy(detail.accuracy_status);
      setCompetitors(detail.competitors || []);
      setExternalKey('');
      setNotes(detail.notes || '');
      setConfirmMode('default');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (props.open) {
      loadMeta();
      if (props.sampleId) {
        loadDetail(props.sampleId);
      } else {
        setQuestionId(undefined);
        setPlatform('');
        setModelName('');
        setSearchMode('unknown');
        setLocale('zh-CN');
        setRegion('');
        setQueryVariant('');
        setSampledAt(dayjs());
        setAnswerText('');
        setCitations([]);
        setScreenshotIds([]);
        setScreenshots([]);
        setObservable(false);
        setBrandMentioned(2);
        setLevel(9);
        setSentiment(9);
        setAccuracy(0);
        setCompetitors([]);
        setExternalKey('');
        setNotes('');
        setConfirmMode('default');
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.sampleId]);

  const updateCitation = (index: number, patch: Partial<CitationRow>) => {
    setCitations((prev) =>
      prev.map((c, i) => (i === index ? { ...c, ...patch } : c)),
    );
  };

  const addCitation = () => {
    setCitations((prev) => [...prev, { url: '', title: '' }]);
  };

  const removeCitation = (index: number) => {
    setCitations((prev) => prev.filter((_, i) => i !== index));
  };

  const onAnalyze = async () => {
    if (!questionId || !answerText.trim()) {
      message.warning(t('plugin.geo.sample.analyzeHint'));
      return;
    }
    setAnalyzing(true);
    try {
      const res = await analyzeGeoSample({
        question_id: questionId,
        answer_text: answerText,
        citations: citations.map((c) => ({ url: c.url, title: c.title })),
      });
      const data = res.data || {};
      setBrandMentioned(data.suggested_brand_mentioned ? 1 : 0);
      setCompetitors(data.suggested_competitors || []);
      const incoming: GeoAnalyzeCitation[] = data.suggested_citations || [];
      setCitations((prev) => {
        const existing = new Set(prev.map((c) => c.url));
        const added = incoming
          .filter((c) => !existing.has(c.url))
          .map((c) => ({ url: c.url, title: c.domain || '' }));
        return [...prev, ...added];
      });
      message.success(res.msg || t('plugin.geo.sample.analyzeDone'));
    } finally {
      setAnalyzing(false);
    }
  };

  const onUpload = async (e: any) => {
    const file: File = e.file;
    if (!file) return;
    if (screenshotIds.length >= MAX_SCREENSHOTS) {
      message.warning(t('plugin.geo.sample.screenshotLimit'));
      return;
    }
    if (file.size > MAX_SCREENSHOT_BYTES) {
      message.error(t('plugin.geo.sample.screenshotSizeHint'));
      return;
    }
    const formData = new FormData();
    formData.append('file', file);
    const res = await uploadAttachment(formData);
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.uploadFailed'));
      return;
    }
    const id = res.data?.id;
    if (id) {
      const previewUrl =
        res.data?.file_path || res.data?.thumb || res.data?.file_location || '';
      setScreenshotIds((prev) => [...prev, id]);
      setScreenshots((prev) => [
        ...prev,
        { id, file_name: file.name, url: previewUrl },
      ]);
    }
  };

  const removeScreenshot = (id: number) => {
    setScreenshotIds((prev) => prev.filter((x) => x !== id));
    setScreenshots((prev) => prev.filter((x) => x.id !== id));
  };

  const onSave = async () => {
    if (!questionId) {
      message.warning(t('plugin.geo.sample.questionRequired'));
      return;
    }
    if (!answerText.trim()) {
      message.warning(t('plugin.geo.sample.answerRequired'));
      return;
    }
    setSaving(true);
    try {
      const body: Record<string, any> = {
        id: props.sampleId || 0,
        question_id: questionId,
        platform,
        model_name: modelName,
        search_mode: searchMode,
        locale,
        region,
        query_variant: queryVariant,
        sampled_at: sampledAt ? sampledAt.unix() : Math.floor(Date.now() / 1000),
        answer_text: answerText,
        screenshot_ids: screenshotIds,
        citations: citations
          .filter((c) => isSafeHttpUrl(c.url))
          .map((c) => ({ url: c.url, title: c.title })),
        citation_observable: observable,
        brand_mentioned: brandMentioned,
        recommendation_level: level,
        sentiment,
        accuracy_status: accuracy,
        competitors,
        external_key: externalKey,
        notes,
      };
      if (confirmMode === 'yes') body.confirm = true;
      else if (confirmMode === 'no') body.confirm = false;

      const res = await saveGeoSample(body);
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

  const brandOptions = [
    { label: t('plugin.geo.sample.brand.no'), value: 0 },
    { label: t('plugin.geo.sample.brand.yes'), value: 1 },
    { label: t('plugin.geo.sample.brand.pending'), value: 2 },
  ];
  const levelOptions = [
    { label: t('plugin.geo.sample.level.0'), value: 0 },
    { label: t('plugin.geo.sample.level.1'), value: 1 },
    { label: t('plugin.geo.sample.level.2'), value: 2 },
    { label: t('plugin.geo.sample.level.3'), value: 3 },
    { label: t('plugin.geo.sample.level.4'), value: 4 },
    { label: t('plugin.geo.sample.level.9'), value: 9 },
  ];
  const sentimentOptions = [
    { label: t('plugin.geo.sample.sentiment.0'), value: 0 },
    { label: t('plugin.geo.sample.sentiment.1'), value: 1 },
    { label: t('plugin.geo.sample.sentiment.2'), value: 2 },
    { label: t('plugin.geo.sample.sentiment.9'), value: 9 },
  ];
  const accuracyOptions = [
    { label: t('plugin.geo.sample.accuracy.0'), value: 0 },
    { label: t('plugin.geo.sample.accuracy.1'), value: 1 },
    { label: t('plugin.geo.sample.accuracy.2'), value: 2 },
    { label: t('plugin.geo.sample.accuracy.3'), value: 3 },
    { label: t('plugin.geo.sample.accuracy.4'), value: 4 },
  ];

  const uploadFileList: UploadFile[] = screenshots.map((s) => ({
    uid: String(s.id),
    name: s.file_name,
    status: 'done',
    url: s.url || undefined,
  }));

  return (
    <Drawer
      title={
        props.sampleId
          ? t('plugin.geo.sample.edit')
          : t('plugin.geo.sample.add')
      }
      open={props.open}
      width={680}
      onClose={props.onClose}
      destroyOnClose
      loading={loading}
      footer={
        <Space style={{ float: 'right' }}>
          <Button onClick={props.onClose}>
            {t('plugin.geo.common.cancel')}
          </Button>
          <Button type="primary" loading={saving} onClick={onSave}>
            {t('plugin.geo.common.save')}
          </Button>
        </Space>
      }
    >
      <Form layout="vertical">
        <Space wrap size={16}>
          <Form.Item
            label={t('plugin.geo.sample.question')}
            required
            style={{ minWidth: 260 }}
          >
            <Select
              showSearch
              options={questionOptions}
              value={questionId}
              onChange={setQuestionId}
              placeholder={t('plugin.geo.sample.questionRequired')}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.platform')}>
            <Select
              options={platformOptions}
              value={platform}
              onChange={setPlatform}
              placeholder={t('plugin.geo.common.platform')}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.model_name')}>
            <Input
              maxLength={64}
              value={modelName}
              onChange={(e) => setModelName(e.target.value)}
            />
          </Form.Item>
        </Space>
        <Space wrap size={16}>
          <Form.Item label={t('plugin.geo.sample.search_mode')}>
            <Select
              value={searchMode}
              onChange={setSearchMode}
              options={GEO_SEARCH_MODES.map((v) => ({
                label: t(`plugin.geo.sample.search.${v}`),
                value: v,
              }))}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.common.locale')}>
            <LocaleAutoComplete
              value={locale}
              style={{ width: 180 }}
              onChange={setLocale}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.region')}>
            <Input
              maxLength={64}
              value={region}
              onChange={(e) => setRegion(e.target.value)}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.sampled_at')}>
            <DatePicker
              showTime
              value={sampledAt}
              onChange={(v) => setSampledAt(v || dayjs())}
            />
          </Form.Item>
        </Space>

        <Form.Item label={t('plugin.geo.sample.query_variant')}>
          <Input
            maxLength={500}
            value={queryVariant}
            onChange={(e) => setQueryVariant(e.target.value)}
          />
        </Form.Item>

        <Form.Item
          label={t('plugin.geo.sample.answer_text')}
          required
          extra={t('plugin.geo.sample.answerPlainHint')}
        >
          <Input.TextArea
            rows={7}
            maxLength={100000}
            value={answerText}
            onChange={(e) => setAnswerText(e.target.value)}
          />
        </Form.Item>

        <Space wrap>
          <Button onClick={onAnalyze} loading={analyzing}>
            {t('plugin.geo.sample.analyze')}
          </Button>
          <span style={{ color: '#888', fontSize: 12 }}>
            {t('plugin.geo.sample.analyzeHint')}
          </span>
        </Space>

        <Form.Item label={t('plugin.geo.sample.citations')} style={{ marginTop: 16 }}>
          <Space direction="vertical" style={{ width: '100%' }}>
            {citations.map((c, index) => (
              <Space key={index} wrap align="center">
                <Input
                  style={{ width: 280 }}
                  placeholder="https://"
                  value={c.url}
                  onChange={(e) => updateCitation(index, { url: e.target.value })}
                />
                <Input
                  style={{ width: 200 }}
                  placeholder={t('plugin.geo.sample.citation_title')}
                  value={c.title}
                  onChange={(e) => updateCitation(index, { title: e.target.value })}
                />
                <Button size="small" danger onClick={() => removeCitation(index)}>
                  {t('plugin.geo.common.delete')}
                </Button>
              </Space>
            ))}
            <Button type="dashed" size="small" onClick={addCitation}>
              {t('plugin.geo.sample.addCitation')}
            </Button>
          </Space>
        </Form.Item>

        <Form.Item
          label={t('plugin.geo.sample.screenshots')}
          extra={t('plugin.geo.sample.screenshotHint')}
        >
          <Upload
            accept="jpg,jpeg,png,webp"
            multiple
            fileList={uploadFileList}
            customRequest={onUpload}
            onRemove={(file) => removeScreenshot(Number(file.uid))}
          >
            {screenshotIds.length < MAX_SCREENSHOTS ? (
              <Button>{t('plugin.geo.sample.uploadScreenshot')}</Button>
            ) : null}
          </Upload>
          <div style={{ color: '#888', fontSize: 12 }}>
            {t('plugin.geo.sample.privacyHint')}
          </div>
        </Form.Item>

        <Space wrap size={16}>
          <Form.Item label={t('plugin.geo.sample.observable')}>
            <Switch checked={observable} onChange={setObservable} />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.brand_mentioned')}>
            <Select
              style={{ width: 160 }}
              options={brandOptions}
              value={brandMentioned}
              onChange={setBrandMentioned}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.recommendation_level')}>
            <Select
              style={{ width: 180 }}
              options={levelOptions}
              value={level}
              onChange={setLevel}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.sentiment')}>
            <Select
              style={{ width: 140 }}
              options={sentimentOptions}
              value={sentiment}
              onChange={setSentiment}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.sample.accuracy_status')}>
            <Select
              style={{ width: 160 }}
              options={accuracyOptions}
              value={accuracy}
              onChange={setAccuracy}
            />
          </Form.Item>
        </Space>

        <Form.Item label={t('plugin.geo.sample.competitors')}>
          <Select
            mode="tags"
            tokenSeparators={[',', '，']}
            value={competitors}
            onChange={setCompetitors}
          />
        </Form.Item>
        <Space wrap size={16}>
          <Form.Item label={t('plugin.geo.sample.external_key')}>
            <Input
              maxLength={128}
              value={externalKey}
              onChange={(e) => setExternalKey(e.target.value)}
            />
          </Form.Item>
          <Form.Item label={t('plugin.geo.common.notes')}>
            <Input.TextArea
              rows={2}
              maxLength={1000}
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
            />
          </Form.Item>
        </Space>

        <Form.Item label={t('plugin.geo.sample.confirmLabel')}>
          <Select
            style={{ width: 220 }}
            value={confirmMode}
            onChange={setConfirmMode}
            options={[
              { label: t('plugin.geo.sample.confirm.default'), value: 'default' },
              { label: t('plugin.geo.sample.confirm.yes'), value: 'yes' },
              { label: t('plugin.geo.sample.confirm.no'), value: 'no' },
            ]}
          />
        </Form.Item>
      </Form>
    </Drawer>
  );
};

export default SampleFormDrawer;
