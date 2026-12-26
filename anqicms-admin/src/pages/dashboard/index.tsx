import { brand } from '@/oem/brand';
import {
  checkVersion,
  getDashboardInfo,
  getGeoCrawlDaily,
  getGeoReferrer,
  getOnboarding,
  getStatisticOrder,
  getStatisticSpider,
  getStatisticSummary,
  getStatisticTraffic,
  setOnboardingDismissed,
} from '@/services';
import { contentEditPath, moduleListPath } from '@/utils/contentRoutes';
import {
  resolveOnboardingStage,
  shouldShowContinueOnboarding,
  type OnboardingStatus,
} from '@/utils/onboarding';
import { isShopMode } from '@/utils/shopMode';
import { getStore, setStore } from '@/utils/store';
import { Line } from '@ant-design/plots';
import { PageContainer } from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl, useModel } from '@umijs/max';
import {
  Button,
  Card,
  Col,
  Row,
  Space,
  Statistic,
  Tabs,
  Tag,
  Tooltip,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { Suspense, useEffect, useState } from 'react';
import Guide from './components/guide';
import OnboardingChecklist from './components/onboardingChecklist';
import StatisticsRow, { IncludeCountCard } from './components/statistics';
import './index.less';

const { TabPane } = Tabs;

const Dashboard: React.FC = () => {
  const { initialState, setInitialState } = useModel('@@initialState');
  const [data, setData] = useState<any>({});
  const [ordersData, setOrdersData] = useState<any[]>([]);
  const [spiderData, setSpiderData] = useState<any[]>([]);
  const [trafficData, setTrafficData] = useState<any[]>([]);
  const [infoData, setInfoData] = useState<any>({});
  const [newVersion, setNewVersion] = useState<any>(null);
  const [showGuide, setShowGuide] = useState<boolean>(false);
  const [exact, setExact] = useState<boolean>(true);
  const [stage, setStage] = useState<'loading' | 'setup' | 'operating'>(
    'loading',
  );
  const [onboarding, setOnboarding] = useState<OnboardingStatus | null>(null);
  const [dismissing, setDismissing] = useState<boolean>(false);
  const [aiObservation, setAiObservation] = useState({
    crawl7d: 0,
    referrerToday: 0,
  });
  const intl = useIntl();

  // 订单统计只在商城模式下有意义：普通内容模式既隐藏该选项卡，也不再请求订单数据。
  // initialState.system 在首屏渲染前已由 getInitialState 取回，这里不会出现先显示后隐藏的闪烁。
  const shopMode = isShopMode(initialState?.system);

  const getSummary = (ex: boolean) => {
    const hide = message.loading(
      {
        content: 'loading...',
        key: 'loading',
      },
      0,
    );
    getStatisticSummary({
      exact: ex,
    })
      .then((res) => {
        setData(res.data || {});
        setExact(res.data?.exact || false);
        // 商城引导继续使用 show_guide + localStorage close_guide；
        // 内容模式不再消费 show_guide（由服务端建站清单取代）。
        let needShow = shopMode
          ? res.data?.show_guide || false
          : false;
        if (needShow) {
          const hasClose = getStore('close_guide') || false;
          if (hasClose) {
            needShow = false;
          }
        }
        setShowGuide(needShow);
      })
      .catch(() => {})
      .finally(() => {
        hide();
      });
  };

  const getSetting = async () => {
    getSummary(false);
    if (shopMode) {
      getStatisticOrder()
        .then((res) => {
          setOrdersData(res.data || []);
        })
        .catch(() => {});
    }
    getStatisticTraffic()
      .then((res) => {
        setTrafficData(res.data || []);
      })
      .catch(() => {});
    getStatisticSpider()
      .then((res) => {
        setSpiderData(res.data || []);
      })
      .catch(() => {});
    getDashboardInfo()
      .then((res) => {
        setInfoData(res.data || []);
      })
      .catch(() => {});
    Promise.all([getGeoCrawlDaily({ days: 7 }), getGeoReferrer()])
      .then(([crawlRes, referrerRes]) => {
        const crawlRows = Array.isArray(crawlRes.data) ? crawlRes.data : [];
        const referrerRows = Array.isArray(referrerRes.data)
          ? referrerRes.data
          : [];
        setAiObservation({
          crawl7d: crawlRows.reduce(
            (sum: number, row: any) => sum + (Number(row.requests) || 0),
            0,
          ),
          referrerToday: referrerRows.reduce(
            (sum: number, row: any) => sum + (Number(row.requests) || 0),
            0,
          ),
        });
      })
      .catch(() => {});
    checkVersion()
      .then((res) => {
        setNewVersion(res.data || null);
      })
      .catch(() => {});
  };

  useEffect(() => {
    // 首屏先判定生命周期：建站期（setup）只展示任务清单，不请求统计/图表/信息接口；
    // 运营期（operating）恢复原有仪表盘；接口失败按运营期处理，首页不空白。
    getOnboarding()
      .then((res) => {
        const status = (res?.data || null) as OnboardingStatus | null;
        setOnboarding(status);
        const next = resolveOnboardingStage(status, false);
        setStage(next);
        if (next === 'operating') {
          getSetting();
        }
      })
      .catch(() => {
        setOnboarding(null);
        setStage('operating');
        getSetting();
      });
  }, []);

  const handleDismissOnboarding = async () => {
    setDismissing(true);
    try {
      const res = await setOnboardingDismissed({ dismissed: true });
      if (res && res.code !== undefined && res.code !== 0) {
        message.error(
          res.msg ||
            intl.formatMessage({ id: 'dashboard.onboarding.dismiss.failed' }),
        );
        return;
      }
      setOnboarding((prev) =>
        prev ? { ...prev, dismissed: true, stage: 'operating' } : prev,
      );
      setStage('operating');
      getSetting();
    } catch (e: any) {
      message.error(
        e?.msg ||
          intl.formatMessage({ id: 'dashboard.onboarding.dismiss.failed' }),
      );
    } finally {
      setDismissing(false);
    }
  };

  const handleContinueOnboarding = async () => {
    try {
      const res = await setOnboardingDismissed({ dismissed: false });
      if (res && res.code !== undefined && res.code !== 0) {
        message.error(
          res.msg ||
            intl.formatMessage({ id: 'dashboard.onboarding.continue.failed' }),
        );
        return;
      }
      const statusRes = await getOnboarding();
      const status = (statusRes?.data || null) as OnboardingStatus | null;
      setOnboarding(status);
      const next = resolveOnboardingStage(status, false);
      setStage(next);
    } catch (e: any) {
      message.error(
        e?.msg ||
          intl.formatMessage({ id: 'dashboard.onboarding.continue.failed' }),
      );
    }
  };

  const handleSetupPreview = () => {
    const baseUrl =
      (onboarding?.preview_url || '').trim() ||
      (initialState?.system?.base_url || '').trim();
    if (baseUrl) {
      window.open(baseUrl, '_blank');
    }
  };

  const handleJump = (str: string) => {
    history.push(str);
  };

  const handlePreview = async () => {
    let baseUrl = '';
    if (!initialState?.system) {
      const system = await initialState?.fetchSystemSetting?.();
      if (system) {
        await setInitialState((s) => ({
          ...s,
          system: system,
        }));
      }
      baseUrl = system?.base_url || '';
    } else {
      baseUrl = initialState?.system?.base_url || '';
    }
    window.open(baseUrl);
    return;
  };

  const handleCloseGuide = () => {
    setStore('close_guide', true);
    setShowGuide(false);
  };

  const ordersConfig = {
    data: ordersData,
    //padding: 'auto',
    xField: 'date',
    yField: 'value',
    seriesField: 'label',
    colorField: 'label',
    xAxis: {
      // type: 'timeCat',
      tickCount: 5,
    },
    smooth: true,
  };

  const trafficConfig = {
    data: trafficData,
    //padding: 'auto',
    xField: 'date',
    yField: 'value',
    seriesField: 'label',
    colorField: 'label',
    xAxis: {
      // type: 'timeCat',
      tickCount: 5,
    },
    smooth: true,
  };

  const spiderConfig = {
    data: spiderData,
    //padding: 'auto',
    xField: 'date',
    yField: 'value',
    seriesField: 'label',
    colorField: 'label',
    xAxis: {
      // type: 'timeCat',
      tickCount: 5,
    },
    smooth: true,
  };

  const databaseTypeLabel =
    infoData.database_type === 'postgres'
      ? 'PostgreSQL'
      : infoData.database_type === 'mysql'
      ? 'MySQL'
      : infoData.database_type || '-';

  const showContinueEntry =
    stage === 'operating' && shouldShowContinueOnboarding(onboarding);

  if (stage === 'loading') {
    return (
      <PageContainer extra={<div></div>}>
        <Card bordered={false} loading />
      </PageContainer>
    );
  }

  if (stage === 'setup' && onboarding) {
    return (
      <PageContainer extra={<div></div>}>
        <OnboardingChecklist
          status={onboarding}
          dismissing={dismissing}
          onJump={handleJump}
          onDismiss={handleDismissOnboarding}
          onPreview={handleSetupPreview}
        />
      </PageContainer>
    );
  }

  return (
    <PageContainer
      extra={
        showContinueEntry ? (
          <Space>
            <span style={{ color: 'rgba(0, 0, 0, 0.45)' }}>
              <FormattedMessage id="dashboard.onboarding.collapsed" />
            </span>
            <Button type="link" onClick={handleContinueOnboarding}>
              <FormattedMessage id="dashboard.onboarding.continue-entry" />
            </Button>
          </Space>
        ) : (
          <div></div>
        )
      }
    >
      {shopMode && showGuide && (
        <Suspense fallback={null}>
          <Guide
            shopMode={shopMode}
            onJump={handleJump}
            onPreview={handlePreview}
            onClose={handleCloseGuide}
          />
        </Suspense>
      )}
      <Suspense fallback={null}>
        <StatisticsRow
          loading={false}
          data={data}
          exact={exact}
          getExactCount={() => {
            getSummary(true);
          }}
          aiObservation={aiObservation}
        />
      </Suspense>
      <Row gutter={20}>
        <Col sm={18} xs={24}>
          <Card
            title={intl.formatMessage({ id: 'dashboard.quick' })}
            extra={
              <Button onClick={() => handleJump(contentEditPath())}>
                <FormattedMessage id="dashboard.guide.step.publish" />
              </Button>
            }
          >
            <Row gutter={16}>
              {data.archive_counts?.map((item: any, index: number) => (
                <Col
                  flex={1}
                  key={index}
                  onClick={() => {
                    // 逐模型跳转按 kind + 站点模式分流，不再一律写死 /product/index
                    handleJump(moduleListPath(item));
                  }}
                >
                  <Statistic
                    className="link"
                    title={item.name}
                    value={item.total}
                  />
                </Col>
              ))}
              <Col
                flex={1}
                onClick={() => {
                  handleJump('/archive/category');
                }}
              >
                <Statistic
                  className="link"
                  title={intl.formatMessage({ id: 'menu.archive.category' })}
                  value={data.category_count}
                />
              </Col>
              <Col
                flex={1}
                onClick={() => {
                  handleJump('/plugin/system/friendlink');
                }}
              >
                <Statistic
                  className="link"
                  title={intl.formatMessage({
                    id: 'menu.plugin.system.friendlink',
                  })}
                  value={data.link_count}
                />
              </Col>
              <Col
                flex={1}
                onClick={() => {
                  handleJump('/plugin/interaction/guestbook');
                }}
              >
                <Statistic
                  className="link"
                  title={intl.formatMessage({
                    id: 'menu.plugin.interaction.guestbook',
                  })}
                  value={data.guestbook_count}
                />
              </Col>
              <Col
                flex={1}
                onClick={() => {
                  handleJump('/archive/page');
                }}
              >
                <Statistic
                  className="link"
                  title={intl.formatMessage({ id: 'menu.archive.page' })}
                  value={data.page_count}
                />
              </Col>
              <Col
                flex={1}
                onClick={() => {
                  handleJump('/archive/attachment');
                }}
              >
                <Statistic
                  className="link"
                  title={intl.formatMessage({ id: 'menu.archive.attachment' })}
                  value={data.attachment_count}
                />
              </Col>
              <Col
                flex={1}
                onClick={() => {
                  handleJump('/design/index');
                }}
              >
                <Statistic
                  className="link"
                  title={intl.formatMessage({ id: 'menu.design' })}
                  value={data.template_count}
                />
              </Col>
            </Row>
          </Card>
          <IncludeCountCard data={data} />
          <Suspense fallback={null}>
            <Card
              style={{ marginTop: '24px' }}
              bordered={false}
              bodyStyle={{ padding: '0 24px 24px' }}
            >
              <div className="statistic-card">
                <Tabs
                  size="large"
                  defaultActiveKey="traffic"
                  tabBarStyle={{ marginBottom: 24 }}
                >
                  {shopMode && (
                    <TabPane
                      tab={intl.formatMessage({ id: 'menu.statistic.orders' })}
                      key="orders"
                    >
                      <div className="statistic-bar">
                        <Line {...ordersConfig} />
                      </div>
                    </TabPane>
                  )}
                  <TabPane
                    tab={intl.formatMessage({ id: 'menu.statistic.traffic' })}
                    key="traffic"
                  >
                    <div className="statistic-bar">
                      <Line {...trafficConfig} />
                    </div>
                  </TabPane>
                  <TabPane
                    tab={intl.formatMessage({ id: 'menu.statistic.spider' })}
                    key="spider"
                  >
                    <div className="statistic-bar">
                      <Line {...spiderConfig} />
                    </div>
                  </TabPane>
                </Tabs>
              </div>
            </Card>
          </Suspense>
        </Col>
        <Col sm={6} xs={24}>
          <Card title={intl.formatMessage({ id: 'dashboard.login-info' })}>
            <Row gutter={24}>
              <Col span={12}>
                <div className="info-card">
                  <div className="title">
                    <FormattedMessage id="dashboard.login-info.this-time" />
                  </div>
                  <p>
                    {infoData.now_login
                      ? dayjs(infoData.now_login.created_time * 1000).format(
                          'MM-DD HH:mm',
                        )
                      : '-'}
                  </p>
                  <div>{infoData.now_login?.ip}</div>
                </div>
              </Col>
              <Col span={12}>
                <div className="info-card">
                  <div className="title">
                    <FormattedMessage id="dashboard.login-info.last-time" />
                  </div>
                  <p>
                    {infoData.last_login
                      ? dayjs(infoData.last_login.created_time * 1000).format(
                          'MM-DD HH:mm',
                        )
                      : '-'}
                  </p>
                  <div>{infoData.last_login?.ip}</div>
                </div>
              </Col>
            </Row>
          </Card>
          <Card
            style={{ marginTop: '24px' }}
            title={intl.formatMessage({ id: 'dashboard.web-info' })}
          >
            <Row gutter={[16, 24]}>
              <Col span={12}>
                <div className="info-card">
                  <div className="title">
                    <FormattedMessage id="setting.system.site-name" />
                  </div>
                  <div>{infoData.system?.site_name}</div>
                </div>
              </Col>
              <Col span={12}>
                <div className="info-card">
                  <div className="title">
                    <FormattedMessage id="setting.system.template-type" />
                  </div>
                  <div>
                    {infoData.system?.template_type === 2
                      ? intl.formatMessage({
                          id: 'setting.system.template-type.pc-m',
                        })
                      : infoData.system?.template_type === 1
                      ? intl.formatMessage({
                          id: 'setting.system.template-type.code',
                        })
                      : intl.formatMessage({
                          id: 'setting.system.template-type.auto',
                        })}
                  </div>
                </div>
              </Col>
              <Col span={24}>
                <div className="info-card">
                  <div className="title">
                    <FormattedMessage id="setting.system.base-url" />
                  </div>
                  <div>{infoData.system?.base_url}</div>
                </div>
              </Col>
            </Row>
          </Card>
          <Card
            style={{ marginTop: '24px' }}
            title={intl.formatMessage({ id: 'dashboard.soft-info' })}
            extra={
              newVersion &&
              !newVersion.trial && (
                <Tooltip
                  title={intl.formatMessage({
                    id: 'dashboard.soft-info.click-to-upgrade',
                  })}
                >
                  <span
                    onClick={() => handleJump('/tool/upgrade')}
                    className="new-version-tips"
                  >
                    <FormattedMessage id="dashboard.soft-info.new-version" />
                    <span className="version">{newVersion.version}</span>
                  </span>
                </Tooltip>
              )
            }
          >
            <p>
              <FormattedMessage id="dashboard.soft-info.version" />
              <Space>
                {infoData.version}
                {infoData.trial && (
                  <Tag color="orange">
                    <FormattedMessage id="dashboard.soft-info.trial-version" />
                  </Tag>
                )}
              </Space>
            </p>
            <p>
              <FormattedMessage id="dashboard.soft-info.database-type" />
              {databaseTypeLabel}
            </p>
            <p>
              <FormattedMessage id="dashboard.soft-info.memory-usage" />
              {(infoData.memory_usage / 1024 / 1024).toFixed(1)} MB
            </p>
            <p>
              <FormattedMessage id="dashboard.soft-info.official-web" />
              <a
                href={brand.website}
                target={'_blank'}
                rel="noreferrer"
              >
                {`${brand.website}`}
              </a>
            </p>
            <div>
              <FormattedMessage id="dashboard.soft-info.description" />
            </div>
          </Card>
        </Col>
      </Row>
    </PageContainer>
  );
};

export default Dashboard;
