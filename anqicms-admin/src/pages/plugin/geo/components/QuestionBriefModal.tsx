import {
  generateGeoQuestionBrief,
  type GeoQuestionBriefResult,
} from '@/services';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Tag,
  message,
} from 'antd';
import React, { useEffect, useState } from 'react';

export type QuestionBriefModalProps = {
  open: boolean;
  questionId: number | null;
  initialTitle?: string;
  onClose: () => void;
};

const QuestionBriefModal: React.FC<QuestionBriefModalProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [kind, setKind] = useState<string>('answer_block');
  const [title, setTitle] = useState<string>('');
  const [content, setContent] = useState<string>('');
  const [loading, setLoading] = useState<boolean>(false);
  const [result, setResult] = useState<GeoQuestionBriefResult | null>(null);
  const [warning, setWarning] = useState<string>('');

  useEffect(() => {
    if (props.open) {
      setKind('answer_block');
      setTitle(props.initialTitle || '');
      setContent('');
      setResult(null);
      setWarning('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.initialTitle]);

  const onGenerate = async () => {
    if (!props.questionId) {
      message.warning(t('plugin.geo.brief.questionRequired'));
      return;
    }
    setLoading(true);
    setResult(null);
    try {
      const res = await generateGeoQuestionBrief({
        question_id: props.questionId,
        kind: kind as any,
        title: title.trim() || undefined,
        content: content.trim() || undefined,
      });
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.common.loadFailed'));
        return;
      }
      const data = (res.data || {}) as GeoQuestionBriefResult;
      setResult(data);
      setWarning(res.warning || data.warning || '');
      if (!data.text && !(data.items || []).length) {
        message.warning(res.msg || t('plugin.geo.brief.noResult'));
      }
    } finally {
      setLoading(false);
    }
  };

  const kindOptions = [
    { label: t('plugin.geo.brief.kind.answer_block'), value: 'answer_block' },
    { label: t('plugin.geo.brief.kind.key_points'), value: 'key_points' },
    { label: t('plugin.geo.brief.kind.faq'), value: 'faq' },
    { label: t('plugin.geo.brief.kind.sources'), value: 'sources' },
  ];

  return (
    <Modal
      title={t('plugin.geo.brief.title')}
      open={props.open}
      onCancel={props.onClose}
      width={680}
      footer={
        <Space style={{ float: 'right' }}>
          <Button onClick={props.onClose}>
            {t('plugin.geo.common.cancel')}
          </Button>
          <Button type="primary" loading={loading} onClick={onGenerate}>
            {loading
              ? t('plugin.geo.brief.loading')
              : t('plugin.geo.brief.generate')}
          </Button>
        </Space>
      }
    >
      <Alert
        type="warning"
        showIcon
        style={{ marginBottom: 16 }}
        message={t('plugin.geo.brief.alert')}
      />
      <Form layout="vertical">
        <Form.Item label={t('plugin.geo.brief.kind')}>
          <Select
            style={{ minWidth: 200 }}
            value={kind}
            options={kindOptions}
            onChange={setKind}
          />
        </Form.Item>
        <Form.Item label={t('plugin.geo.brief.titleLabel')}>
          <Input
            value={title}
            maxLength={255}
            onChange={(e) => setTitle(e.target.value)}
            placeholder={t('plugin.geo.brief.titlePlaceholder')}
          />
        </Form.Item>
        <Form.Item label={t('plugin.geo.brief.contentLabel')}>
          <Input.TextArea
            rows={4}
            value={content}
            onChange={(e) => setContent(e.target.value)}
            placeholder={t('plugin.geo.brief.contentPlaceholder')}
          />
        </Form.Item>
      </Form>

      {warning ? (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message={warning}
        />
      ) : null}

      {result ? (
        <Space direction="vertical" style={{ width: '100%' }}>
          {result.verified ? (
            <Tag color="green">{t('plugin.geo.brief.verified')}</Tag>
          ) : null}
          {result.text ? (
            <pre
              style={{
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-word',
                background: '#fafafa',
                padding: 12,
                borderRadius: 6,
                margin: 0,
                fontSize: 13,
              }}
            >
              {result.text}
            </pre>
          ) : null}
          {(result.items || []).length > 0 ? (
            <div>
              <div style={{ fontWeight: 600, marginBottom: 4 }}>
                {t('plugin.geo.brief.items')}
              </div>
              <ul style={{ margin: 0, paddingLeft: 18 }}>
                {result.items.map((item, idx) => (
                  <li key={idx}>{item}</li>
                ))}
              </ul>
            </div>
          ) : null}
          {(result.warnings || []).length > 0 ? (
            <Alert
              type="warning"
              showIcon
              message={t('plugin.geo.brief.warnings')}
              description={
                <ul style={{ margin: 0, paddingLeft: 18 }}>
                  {result.warnings.map((w, idx) => (
                    <li key={idx}>{w}</li>
                  ))}
                </ul>
              }
            />
          ) : null}
          {kind === 'faq' ? (
            <Alert type="info" showIcon message={t('plugin.geo.brief.faqHint')} />
          ) : null}
        </Space>
      ) : null}
    </Modal>
  );
};

export default QuestionBriefModal;
