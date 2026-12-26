import {
  countRequiredSteps,
  filterGeoBaselineSteps,
  pickPrimaryStep,
  type OnboardingStatus,
  type OnboardingStep,
} from '@/utils/onboarding';
import {
  CheckCircleFilled,
  ClockCircleOutlined,
  MinusCircleOutlined,
  StopOutlined,
} from '@ant-design/icons';
import { FormattedMessage, useIntl, useModel } from '@umijs/max';
import { Button, Card, Collapse, Progress, Space, Tag } from 'antd';
import React, { useMemo } from 'react';
import GeoBaselineSteps, { geoBaselineSteps } from './geoBaseline';

type OnboardingChecklistProps = {
  status: OnboardingStatus;
  dismissing?: boolean;
  onJump: (path: string) => void;
  onDismiss: () => void;
  onPreview: () => void;
};

const stepTitleId = (key: string) => `dashboard.onboarding.step.${key}.title`;
const stepDescId = (key: string) => `dashboard.onboarding.step.${key}.desc`;

const OnboardingChecklist: React.FC<OnboardingChecklistProps> = ({
  status,
  dismissing = false,
  onJump,
  onDismiss,
  onPreview,
}) => {
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');

  const steps = Array.isArray(status.steps) ? status.steps : [];
  const requiredSteps = steps.filter(
    (step) => step.required && step.applicable,
  );
  const backupStep = steps.find(
    (step) => step.key === 'backup' && step.applicable,
  ) || steps.find((step) => step.key === 'backup');

  // 后端给出的 required_total/required_done 为准；缺失时按步骤兜底
  const computed = countRequiredSteps(steps);
  const total =
    typeof status.required_total === 'number' && status.required_total > 0
      ? status.required_total
      : computed.total;
  const done =
    typeof status.required_total === 'number' && status.required_total > 0
      ? status.required_done
      : computed.done;
  const percent = total > 0 ? Math.round((done / total) * 100) : 0;

  const primary = pickPrimaryStep(steps);

  const currentUser = initialState?.currentUser;
  const geoSteps = useMemo(
    () =>
      filterGeoBaselineSteps(geoBaselineSteps, {
        superAdmin:
          currentUser?.id === 1 || currentUser?.group_id === 1,
        permissions: currentUser
          ? currentUser?.group?.setting?.permissions || []
          : null,
      }),
    [currentUser],
  );

  const previewUrl =
    (status.preview_url || '').trim() ||
    (initialState?.system?.base_url || '').trim();

  const renderMissing = (step: OnboardingStep) => {
    if (!step.missing || !step.missing.length) return null;
    return (
      <div
        style={{
          color: 'rgba(0, 0, 0, 0.45)',
          fontSize: 12,
          marginTop: 4,
        }}
      >
        <FormattedMessage id="dashboard.onboarding.missing" />
        {'：'}
        {step.missing.map((item, index) => (
          <span key={item}>
            {index > 0 ? ' / ' : ''}
            <FormattedMessage id={`dashboard.onboarding.missing.${item}`} />
          </span>
        ))}
      </div>
    );
  };

  return (
    <Card
      style={{ marginBottom: 24 }}
      title={<FormattedMessage id="dashboard.onboarding.title" />}
      extra={
        <Space>
          {previewUrl ? (
            <Button type="link" onClick={onPreview}>
              <FormattedMessage id="dashboard.onboarding.preview" />
            </Button>
          ) : null}
          <Button type="link" loading={dismissing} onClick={onDismiss}>
            <FormattedMessage id="dashboard.onboarding.dismiss" />
          </Button>
        </Space>
      }
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 16,
          marginBottom: 16,
        }}
      >
        <Progress
          style={{ flex: 1, margin: 0 }}
          percent={percent}
          showInfo={false}
          size="small"
        />
        <span style={{ whiteSpace: 'nowrap', color: 'rgba(0, 0, 0, 0.65)' }}>
          <FormattedMessage
            id="dashboard.onboarding.progress"
            values={{ done, total }}
          />
        </span>
      </div>

      {primary ? (
        <div style={{ marginBottom: 16 }}>
          <Button
            type="primary"
            onClick={() => onJump(primary.target)}
          >
            <FormattedMessage
              id="dashboard.onboarding.continue"
              values={{
                step: intl.formatMessage({ id: stepTitleId(primary.key) }),
              }}
            />
          </Button>
        </div>
      ) : done < total ? (
        <div
          style={{
            marginBottom: 16,
            color: 'rgba(0, 0, 0, 0.45)',
          }}
        >
          <FormattedMessage id="dashboard.onboarding.no-permission" />
        </div>
      ) : null}

      <div>
        {requiredSteps.map((step) => (
          <div
            key={step.key}
            style={{
              display: 'flex',
              alignItems: 'flex-start',
              gap: 12,
              padding: '12px 0',
              borderBottom: '1px solid #f0f0f0',
            }}
          >
            <div style={{ fontSize: 18, lineHeight: '24px' }}>
              {step.done ? (
                <CheckCircleFilled style={{ color: '#52c41a' }} />
              ) : step.can_act ? (
                <ClockCircleOutlined style={{ color: '#faad14' }} />
              ) : (
                <StopOutlined style={{ color: 'rgba(0, 0, 0, 0.35)' }} />
              )}
            </div>
            <div style={{ flex: 1 }}>
              <div
                style={{
                  fontWeight: step.done ? 400 : 500,
                  color: step.done ? 'rgba(0, 0, 0, 0.45)' : undefined,
                }}
              >
                <FormattedMessage id={stepTitleId(step.key)} />
              </div>
              <div style={{ color: 'rgba(0, 0, 0, 0.55)', fontSize: 13 }}>
                <FormattedMessage id={stepDescId(step.key)} />
              </div>
              {renderMissing(step)}
            </div>
            <div style={{ marginLeft: 12 }}>
              {step.done ? null : step.can_act ? (
                <Button type="link" onClick={() => onJump(step.target)}>
                  <FormattedMessage id="dashboard.onboarding.action.go" />
                </Button>
              ) : (
                <Space size={4}>
                  <Tag>
                    <FormattedMessage id="dashboard.onboarding.no-permission.tag" />
                  </Tag>
                  <span
                    style={{ color: 'rgba(0, 0, 0, 0.45)', fontSize: 12 }}
                  >
                    <FormattedMessage id="dashboard.onboarding.no-permission.tip" />
                  </span>
                </Space>
              )}
            </div>
          </div>
        ))}
      </div>

      {backupStep ? (
        <div
          style={{
            display: 'flex',
            alignItems: 'flex-start',
            gap: 12,
            paddingTop: 16,
          }}
        >
          <div style={{ fontSize: 18, lineHeight: '24px' }}>
            {backupStep.done ? (
              <CheckCircleFilled style={{ color: '#52c41a' }} />
            ) : (
              <MinusCircleOutlined style={{ color: 'rgba(0, 0, 0, 0.35)' }} />
            )}
          </div>
          <div style={{ flex: 1 }}>
            <div>
              <span style={{ color: 'rgba(0, 0, 0, 0.45)' }}>
                <FormattedMessage id="dashboard.onboarding.optional.prefix" />
                {'：'}
              </span>
              <FormattedMessage id={stepTitleId(backupStep.key)} />
            </div>
            <div style={{ color: 'rgba(0, 0, 0, 0.55)', fontSize: 13 }}>
              <FormattedMessage id={stepDescId(backupStep.key)} />
            </div>
          </div>
          <div style={{ marginLeft: 12 }}>
            {backupStep.done ? null : backupStep.can_act ? (
              <Button type="link" onClick={() => onJump(backupStep.target)}>
                <FormattedMessage id="dashboard.onboarding.action.backup" />
              </Button>
            ) : (
              <Tag>
                <FormattedMessage id="dashboard.onboarding.no-permission.tag" />
              </Tag>
            )}
          </div>
        </div>
      ) : null}

      {geoSteps.length ? (
        <Collapse
          ghost
          style={{ marginTop: 16 }}
          items={[
            {
              key: 'geo',
              label: (
                <span style={{ color: 'rgba(0, 0, 0, 0.65)' }}>
                  <FormattedMessage id="dashboard.onboarding.geo.title" />
                </span>
              ),
              children: (
                <GeoBaselineSteps
                  onJump={onJump}
                  steps={geoSteps}
                  titleId=""
                  hintId="dashboard.guide.geo.hint"
                />
              ),
            },
          ]}
        />
      ) : null}
    </Card>
  );
};

export default OnboardingChecklist;
