import { contentListPath } from '@/utils/contentRoutes';
import { InfoCircleOutlined } from '@ant-design/icons';
import { Card, Col, Row, Space, Statistic, Tag, Tooltip } from 'antd';

import { FormattedMessage, Link, useIntl } from '@umijs/max';
import { ChartCard, Field } from './Charts';

const topColResponsiveProps = {
  xs: 24,
  sm: 12,
  md: 12,
  lg: 12,
  xl: 6,
  style: { marginBottom: 24 },
};

// 7 家搜索引擎在收录情况卡片内排成一行，窄屏下横向滚动，不折行。
const includeCountItems = [
  { field: 'baidu_count', labelId: 'dashboard.component.baidu' },
  { field: 'sogou_count', labelId: 'dashboard.component.sogou' },
  { field: 'so_count', labelId: 'dashboard.component.so' },
  { field: 'bing_count', labelId: 'dashboard.component.bing' },
  { field: 'google_count', labelId: 'dashboard.component.google' },
  { field: 'yandex_count', labelId: 'dashboard.component.yandex' },
  { field: 'yahoo_count', labelId: 'dashboard.component.yahoo' },
];

export type AIObservation = {
  crawl7d: number;
  referrerToday: number;
};

export const IncludeCountCard = ({
  loading = false,
  data,
}: {
  loading?: boolean;
  data: any;
}) => {
  const intl = useIntl();
  return (
    <Card
      style={{ marginTop: 24 }}
      loading={loading}
      title={
        <Space size={4}>
          {intl.formatMessage({ id: 'dashboard.component.indexing' })}
          <Tooltip
            title={intl.formatMessage({
              id: 'dashboard.component.indexing-description',
            })}
          >
            <InfoCircleOutlined
              style={{ fontWeight: 'normal', color: 'rgba(0, 0, 0, 0.45)' }}
            />
          </Tooltip>
        </Space>
      }
      bodyStyle={{ padding: '20px 24px' }}
    >
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(7, minmax(78px, 1fr))',
          columnGap: 12,
          overflowX: 'auto',
          textAlign: 'center',
        }}
      >
        {includeCountItems.map((item) => (
          <div key={item.field} style={{ minWidth: 0 }}>
            <Statistic
              title={
                <span style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                  {intl.formatMessage({ id: item.labelId })}
                </span>
              }
              value={data?.include_count?.[item.field] ?? 0}
              valueStyle={{
                fontSize: 22,
                lineHeight: '30px',
                whiteSpace: 'nowrap',
              }}
            />
          </div>
        ))}
      </div>
    </Card>
  );
};

const StatisticsRow = ({
  loading,
  data,
  exact,
  getExactCount,
  aiObservation = { crawl7d: 0, referrerToday: 0 },
}: {
  loading: boolean;
  data: any;
  exact: boolean;
  getExactCount: () => void;
  aiObservation?: AIObservation;
}) => {
  const intl = useIntl();
  return (
    <Row gutter={24}>
      <Col {...topColResponsiveProps}>
        <ChartCard
          bordered={false}
          title={intl.formatMessage({
            id: 'dashboard.component.archive.count',
          })}
          extra={
            !exact && (
              <Tooltip
                title={intl.formatMessage({
                  id: 'content.count.tips.tooltip',
                })}
              >
                <Tag className="link" color="orange" onClick={getExactCount}>
                  <FormattedMessage id="content.count.tips" />
                </Tag>
              </Tooltip>
            )
          }
          action={
            <Tooltip
              title={intl.formatMessage({
                id: 'dashboard.component.archive.count.tips',
              })}
            >
              <InfoCircleOutlined />
            </Tooltip>
          }
          total={
            (data.archive_count?.total || 0) +
            '/' +
            (data.archive_count?.un_release || 0) +
            '/' +
            (data.archive_count?.draft || 0)
          }
          footer={
            <Space>
              <Field
                label={intl.formatMessage({
                  id: 'dashboard.component.lastweek',
                })}
                value={data.archive_count?.last_week || 0}
              />
              <Field
                label={intl.formatMessage({ id: 'dashboard.component.today' })}
                value={data.archive_count?.today || 0}
              />
              <Link to={contentListPath('plan')}>
                <Field
                  label={intl.formatMessage({
                    id: 'dashboard.component.unrelease',
                  })}
                  value={data.archive_count?.un_release || 0}
                />
              </Link>
              <Link to={contentListPath('draft')}>
                <Field
                  label={intl.formatMessage({
                    id: 'dashboard.component.draft',
                  })}
                  value={data.archive_count?.draft || 0}
                />
              </Link>
            </Space>
          }
          contentHeight={46}
        ></ChartCard>
      </Col>

      <Col {...topColResponsiveProps}>
        <ChartCard
          bordered={false}
          loading={loading}
          title={intl.formatMessage({ id: 'dashboard.component.week-traffic' })}
          action={
            <Tooltip
              title={intl.formatMessage({
                id: 'dashboard.component.traffic-description',
              })}
            >
              <InfoCircleOutlined />
            </Tooltip>
          }
          total={data.traffic_count?.total}
          footer={
            <Field
              label={intl.formatMessage({
                id: 'dashboard.component.today-visit',
              })}
              value={data.traffic_count?.today}
            />
          }
          contentHeight={46}
        >
          {/* <TinyArea
          color="#975FE4"
          xField="x"
          height={46}
          forceFit
          yField="y"
          smooth
          data={visitData}
        /> */}
        </ChartCard>
      </Col>
      <Col {...topColResponsiveProps}>
        <ChartCard
          bordered={false}
          loading={loading}
          title={intl.formatMessage({ id: 'dashboard.component.week-spider' })}
          action={
            <Tooltip
              title={intl.formatMessage({
                id: 'dashboard.component.spider-description',
              })}
            >
              <InfoCircleOutlined />
            </Tooltip>
          }
          total={data.spider_count?.total}
          footer={
            <Field
              label={intl.formatMessage({
                id: 'dashboard.component.today-visit',
              })}
              value={data.spider_count?.today}
            />
          }
          contentHeight={46}
        >
          {/* <TinyColumn xField="x" height={46} forceFit yField="y" data={visitData} /> */}
        </ChartCard>
      </Col>
      <Col {...topColResponsiveProps}>
        <ChartCard
          bordered={false}
          loading={loading}
          title={intl.formatMessage({
            id: 'dashboard.component.ai-observation',
          })}
          action={
            <Tooltip
              title={intl.formatMessage({
                id: 'dashboard.component.ai-observation-description',
              })}
            >
              <InfoCircleOutlined />
            </Tooltip>
          }
          contentHeight={68}
        >
          <div
            style={{
              height: 68,
              display: 'grid',
              gridTemplateColumns: '1fr 1fr',
              alignItems: 'center',
              columnGap: 12,
            }}
          >
            <div style={{ minWidth: 0 }}>
              <Statistic
                title={
                  <span style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                    {intl.formatMessage({
                      id: 'dashboard.component.ai-crawl',
                    })}
                  </span>
                }
                value={aiObservation.crawl7d}
                valueStyle={{
                  fontSize: 22,
                  lineHeight: '28px',
                  whiteSpace: 'nowrap',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                }}
              />
            </div>
            <div
              style={{
                minWidth: 0,
                borderLeft: '1px solid #f0f0f0',
                paddingLeft: 12,
              }}
            >
              <Statistic
                title={
                  <span style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                    {intl.formatMessage({
                      id: 'dashboard.component.ai-referrer',
                    })}
                  </span>
                }
                value={aiObservation.referrerToday}
                valueStyle={{
                  fontSize: 22,
                  lineHeight: '28px',
                  whiteSpace: 'nowrap',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                }}
              />
            </div>
          </div>
        </ChartCard>
      </Col>
    </Row>
  );
};

export default StatisticsRow;