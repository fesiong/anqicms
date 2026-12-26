/**
 * 仪表盘「商城版引导」。
 *
 * 内容模式的旧静态引导（NormalGuide）已被服务端驱动的建站任务清单取代，
 * 这里只保留商城版引导：含「添加第一个产品 / 支付 / 物流」等入口，
 * 在普通内容模式下这些路由整组隐藏，因此只在商城模式渲染。
 */
import { brand } from '@/oem/brand';
import { contentEditPath } from '@/utils/contentRoutes';
import {
  FileAddOutlined,
  LayoutOutlined,
  LinkOutlined,
  MoneyCollectOutlined,
  ProductOutlined,
  SendOutlined,
  ShopOutlined,
  TagOutlined,
} from '@ant-design/icons';
import { Button, Card, Col, Row, Space } from 'antd';
import { FormattedMessage } from '@umijs/max';
import React from 'react';
import GeoBaselineSteps from './geoBaseline';

type GuideProps = {
  shopMode?: boolean;
  onJump: (path: string) => void;
  onPreview: () => void;
  onClose: () => void;
};

/** 商城模式引导：来自合并前 mall 分支的原始引导（含产品/支付/物流入口） */
const Guide: React.FC<GuideProps> = ({ onJump, onPreview, onClose }) => (
  <Card className="guide-card" style={{ marginBottom: 24 }}>
    <div className="guide-header">
      <h1>
        <FormattedMessage id="dashboard.guide.name" />
      </h1>
      <p>
        <FormattedMessage id="dashboard.guide.description" />
        <span>
          <a
            className="link"
            href={`${brand.docs}/help`}
            target="_blank"
            rel="noreferrer"
          >
            <FormattedMessage id="dashboard.guide.help" />
          </a>
        </span>
      </p>
      <span className="guild-close" onClick={onClose}>
        <FormattedMessage id="component.close" />
      </span>
    </div>
    <Row gutter={16}>
      <Col flex={1}>
        <div className="guide-start">
          <h2>
            <ShopOutlined />{' '}
            <FormattedMessage id="dashboard.guide.welcome" />
          </h2>
          <div className="main-start">
            <Button
              size="large"
              type="primary"
              onClick={() => onJump('/setting/system')}
            >
              <FormattedMessage id="dashboard.guide.system" />
            </Button>
          </div>
        </div>
      </Col>
      <Col flex={1}>
        <Space
          className="add-design"
          direction="vertical"
          size={16}
          style={{ width: '100%' }}
        >
          <div>
            <h3>
              <ProductOutlined />{' '}
              <FormattedMessage id="dashboard.guide.product" />
            </h3>
            <div className="text-muted">
              <FormattedMessage id="dashboard.guide.product.tips" />
            </div>
          </div>
          <div className="show-button">
            <Button size="large" type="primary">
              <FormattedMessage id="dashboard.guide.product.start" />
            </Button>
          </div>
        </Space>
      </Col>
      <Col flex={1}>
        <Space
          className="add-design"
          direction="vertical"
          size={16}
          style={{ width: '100%' }}
        >
          <div>
            <h3>
              <LayoutOutlined />{' '}
              <FormattedMessage id="dashboard.guide.design" />
            </h3>
            <div className="text-muted">
              <FormattedMessage id="dashboard.guide.design.tips" />
            </div>
          </div>
          <div className="show-button">
            <Button size="large" type="primary">
              <FormattedMessage id="dashboard.guide.design.start" />
            </Button>
          </div>
        </Space>
      </Col>
    </Row>
    <Row gutter={16} className="mt-normal">
      <Col flex={1}>
        <div className="guide-start">
          <h2>
            <FormattedMessage id="dashboard.guide.next" />
          </h2>
          <ul className="guide-list">
            <li className="link" onClick={() => onJump('/setting/pay')}>
              <MoneyCollectOutlined />{' '}
              <FormattedMessage id="dashboard.guide.set-payment" />
            </li>
            <li className="link" onClick={() => onJump('/order/shipping')}>
              <SendOutlined />{' '}
              <FormattedMessage id="dashboard.guide.shipping" />
            </li>
            <li className="link" onClick={() => onJump('/archive/page')}>
              <FileAddOutlined />{' '}
              <FormattedMessage id="dashboard.guide.new-page" />
            </li>
            <li className="link" onClick={() => onJump('/setting/tdk')}>
              <TagOutlined />{' '}
              <FormattedMessage id="dashboard.guide.tdk" />
            </li>
            <li className="link" onClick={onPreview}>
              <LinkOutlined />{' '}
              <FormattedMessage id="dashboard.guide.preview" />
            </li>
          </ul>
        </div>
      </Col>
      <Col flex={1}>
        <div className="guide-start">
          <h2>
            <FormattedMessage id="dashboard.guide.step" />
          </h2>
          <Row>
            <Col flex={1}>
              <ul className="guide-list split">
                <li>
                  1.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/setting/system')}
                  >
                    <FormattedMessage id="menu.setting.system" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.website" />
                </li>
                <li>
                  2.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/setting/content')}
                  >
                    <FormattedMessage id="menu.setting.content" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.website" />
                </li>
                <li>
                  3.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/setting/tdk')}
                  >
                    <FormattedMessage id="menu.setting.tdk" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.semicolon" />
                </li>
                <li>
                  4.{' '}
                  <FormattedMessage id="dashboard.guide.step.create" />
                  <span
                    className="link"
                    onClick={() => onJump('/archive/category')}
                  >
                    <FormattedMessage id="dashboard.guide.category" />
                  </span>
                  ；{' '}
                </li>
                <li>
                  5.{' '}
                  <span className="link" onClick={() => onJump('/archive/page')}>
                    <FormattedMessage id="dashboard.guide.step.create" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.page" />
                </li>
              </ul>
            </Col>
            <Col flex={1}>
              <ul className="guide-list split">
                <li>
                  6.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/setting/nav')}
                  >
                    <FormattedMessage id="menu.setting.nav" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.semicolon" />
                </li>
                <li>
                  7.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/plugin/seo/rewrite')}
                  >
                    <FormattedMessage id="menu.plugin.seo.rewrite" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.semicolon" />
                </li>
                <li>
                  8.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/plugin/seo/robots')}
                  >
                    <FormattedMessage id="menu.plugin.seo.robots" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.semicolon" />
                </li>
                <li>
                  9.{' '}
                  <FormattedMessage id="dashboard.guide.step.change" />
                  <span
                    className="link"
                    onClick={() => onJump('/plugin/seo/sitemap')}
                  >
                    <FormattedMessage id="menu.plugin.seo.sitemap" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.semicolon" />
                </li>
                <li>
                  10.{' '}
                  <span className="link" onClick={() => onJump(contentEditPath())}>
                    <FormattedMessage id="dashboard.guide.step.publish" />
                  </span>
                  <FormattedMessage id="dashboard.guide.step.dot" />
                </li>
              </ul>
            </Col>
          </Row>
        </div>
      </Col>
    </Row>
    <GeoBaselineSteps onJump={onJump} />
  </Card>
);

export default Guide;
