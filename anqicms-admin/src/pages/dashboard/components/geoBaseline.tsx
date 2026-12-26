import type { GeoBaselineStep } from '@/utils/onboarding';
import { FormattedMessage } from '@umijs/max';
import { Col, Row } from 'antd';
import React from 'react';

// GEO 基线五步：顺序即引导顺序，路径与后台菜单路由一一对应。
// 实体与首次审计落到 geo 页的不同 tab，靠 ?tab= 定位（见 pages/plugin/geo/index.tsx）。
export const geoBaselineSteps: GeoBaselineStep[] = [
  { path: '/plugin/seo/geo?tab=setting', labelId: 'dashboard.guide.geo.step.entity' },
  { path: '/plugin/seo/robots', labelId: 'dashboard.guide.geo.step.robots' },
  { path: '/plugin/seo/jsonld', labelId: 'dashboard.guide.geo.step.jsonld' },
  { path: '/plugin/seo/llms', labelId: 'dashboard.guide.geo.step.llms' },
  { path: '/plugin/seo/geo?tab=audit', labelId: 'dashboard.guide.geo.step.audit' },
];

type GeoBaselineStepsProps = {
  onJump: (path: string) => void;
  /** 默认完整五步；建站清单会传入按权限过滤后的子集 */
  steps?: GeoBaselineStep[];
  /** 传空串则不渲染区块标题（放入 Collapse 时由面板标题承担） */
  titleId?: string;
  hintId?: string;
};

const GeoBaselineSteps: React.FC<GeoBaselineStepsProps> = ({
  onJump,
  steps = geoBaselineSteps,
  titleId = 'dashboard.guide.geo.title',
  hintId = 'dashboard.guide.geo.hint',
}) => (
  <div className="guide-geo-baseline" style={{ marginTop: 16 }}>
    {titleId ? (
      <h2>
        <FormattedMessage id={titleId} />
      </h2>
    ) : null}
    <div style={{ color: '#777', marginBottom: 8 }}>
      <FormattedMessage id={hintId} />
    </div>
    <Row gutter={[12, 8]}>
      {steps.map((step, idx) => (
        <Col xs={24} sm={12} md={8} lg={4} key={step.path}>
          <span className="link" onClick={() => onJump(step.path)}>
            {idx + 1}. <FormattedMessage id={step.labelId} />
          </span>
        </Col>
      ))}
    </Row>
  </div>
);

export default GeoBaselineSteps;
