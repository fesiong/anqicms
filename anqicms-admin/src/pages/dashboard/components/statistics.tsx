import { contentListPath } from '@/utils/contentRoutes';
import { InfoCircleOutlined } from '@ant-design/icons';
import { Col, Row, Space, Statistic, Tag, Tooltip } from 'antd';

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

// 7 家搜索引擎分两行排布：首行 4 个（各占 3/12），次行 3 个（各占 4/12），
// 两行都铺满卡片宽度，避免最后一行留出空缺或数值挤在一起。
const includeCountItems = [
  { field: 'baidu_count', labelId: 'dashboard.component.baidu', span: 3 },
  { field: 'sogou_count', labelId: 'dashboard.component.sogou', span: 3 },
  { field: 'so_count', labelId: 'dashboard.component.so', span: 3 },
  { field: 'bing_count', labelId: 'dashboard.component.bing', span: 3 },
  { field: 'google_count', labelId: 'dashboard.component.google', span: 4 },
  { field: 'yandex_count', labelId: 'dashboard.component.yandex', span: 4 },
  { field: 'yahoo_count', labelId: 'dashboard.component.yahoo', span: 4 },
];

const StatisticsRow = ({
  loading,
  data,
  exact,
  getExactCount,
}: {
  loading: boolean;
  data: any;
  exact: boolean;
  getExactCount: () => void;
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
          title={intl.formatMessage({ id: 'dashboard.component.indexing' })}
          action={
            <Tooltip
              title={intl.formatMessage({
                id: 'dashboard.component.indexing-description',
              })}
            >
              <InfoCircleOutlined />
            </Tooltip>
          }
          contentHeight={128}
        >
          <div
            style={{
              height: 128,
              display: 'grid',
              gridTemplateColumns: 'repeat(12, minmax(0, 1fr))',
              alignContent: 'center',
              rowGap: 10,
              textAlign: 'center',
            }}
          >
            {includeCountItems.map((item) => (
              <div
                key={item.field}
                style={{ gridColumn: `span ${item.span}`, minWidth: 0 }}
              >
                <Statistic
                  title={
                    <span style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                      {intl.formatMessage({ id: item.labelId })}
                    </span>
                  }
                  value={data.include_count?.[item.field]}
                  valueStyle={{
                    fontSize: 16,
                    lineHeight: '24px',
                    whiteSpace: 'nowrap',
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                  }}
                />
              </div>
            ))}
          </div>
        </ChartCard>
      </Col>
    </Row>
  );
};

export default StatisticsRow;
