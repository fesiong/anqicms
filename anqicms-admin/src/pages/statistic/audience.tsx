import NewContainer from '@/components/NewContainer';
import {
  getStatisticDeviceReport,
  getStatisticGeoReport,
} from '@/services/statistic';
import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  DatePicker,
  Empty,
  Space,
  Table,
  Tabs,
  message,
} from 'antd';
import dayjs, { Dayjs } from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import type { DeviceMetricRow, GeoMetricRow } from './runtimeHelpers';
import {
  buildDeviceCsvRows,
  buildGeoCsvRows,
  buildStatisticRangeQuery,
  displayDash,
  downloadCsv,
} from './runtimeHelpers';

type AudienceTabKey =
  | 'devices'
  | 'browsers'
  | 'os'
  | 'countries'
  | 'regions'
  | 'cities';

// Backend default window: today and the previous 6 days (7 days inclusive).
const defaultRange = (): [Dayjs, Dayjs] => [
  dayjs().subtract(6, 'day'),
  dayjs(),
];

const StatisticAudience: React.FC = () => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string, values?: Record<string, any>) =>
    intl.formatMessage({ id, defaultMessage }, values);

  const [range, setRange] = useState<[Dayjs, Dayjs]>(defaultRange);
  const [devices, setDevices] = useState<DeviceMetricRow[]>([]);
  const [browsers, setBrowsers] = useState<DeviceMetricRow[]>([]);
  const [osList, setOsList] = useState<DeviceMetricRow[]>([]);
  const [countries, setCountries] = useState<GeoMetricRow[]>([]);
  const [regions, setRegions] = useState<GeoMetricRow[]>([]);
  const [cities, setCities] = useState<GeoMetricRow[]>([]);
  const [loading, setLoading] = useState<boolean>(false);
  const [activeTab, setActiveTab] = useState<AudienceTabKey>('devices');

  const fetchData = useCallback(
    async (nextRange: [Dayjs, Dayjs]) => {
      setLoading(true);
      const query = buildStatisticRangeQuery({
        start_date: nextRange[0].format('YYYY-MM-DD'),
        end_date: nextRange[1].format('YYYY-MM-DD'),
      });
      try {
        const [deviceRes, geoRes] = await Promise.all([
          getStatisticDeviceReport(query),
          getStatisticGeoReport(query),
        ]);
        if (deviceRes?.code === 0) {
          const data = deviceRes?.data || {};
          setDevices(Array.isArray(data.devices) ? data.devices : []);
          setBrowsers(Array.isArray(data.browsers) ? data.browsers : []);
          setOsList(Array.isArray(data.os) ? data.os : []);
        } else {
          message.error(
            deviceRes?.msg || t('statistic.runtime.request-failed'),
          );
          setDevices([]);
          setBrowsers([]);
          setOsList([]);
        }
        if (geoRes?.code === 0) {
          const data = geoRes?.data || {};
          setCountries(Array.isArray(data.countries) ? data.countries : []);
          setRegions(Array.isArray(data.regions) ? data.regions : []);
          setCities(Array.isArray(data.cities) ? data.cities : []);
        } else {
          message.error(geoRes?.msg || t('statistic.runtime.request-failed'));
          setCountries([]);
          setRegions([]);
          setCities([]);
        }
      } catch (e) {
        console.log('fetch audience report failed', e);
        message.error(t('statistic.runtime.request-failed'));
        setDevices([]);
        setBrowsers([]);
        setOsList([]);
        setCountries([]);
        setRegions([]);
        setCities([]);
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  useEffect(() => {
    fetchData(range);
  }, []);

  const handleRangeChange = (values: any) => {
    // RangePicker has allowClear={false}; ignore empty controlled values.
    if (values?.[0] && values?.[1]) {
      const next: [Dayjs, Dayjs] = [values[0], values[1]];
      setRange(next);
      fetchData(next);
    }
  };

  const buildMetricColumns = (
    nameTitle: string,
    field: 'device' | 'browser' | 'os' | 'country' | 'region' | 'city',
  ): any[] => [
    {
      title: nameTitle,
      dataIndex: field,
      ellipsis: true,
      render: (_: any, row: any) => displayDash(row?.[field]),
    },
    {
      title: t('statistic.runtime.pv'),
      dataIndex: 'pv',
      width: 120,
      align: 'right',
      render: (_: any, row: any) => Number(row?.pv) || 0,
    },
    {
      title: t('statistic.runtime.visitors'),
      dataIndex: 'visitors',
      width: 120,
      align: 'right',
      render: (_: any, row: any) => Number(row?.visitors) || 0,
    },
  ];

  const stamp = () => dayjs().format('YYYYMMDD');

  const exportRows = (filenamePart: string, header: any[], rows: any[][]) => {
    if (!rows.length) {
      message.info(t('statistic.runtime.empty'));
      return;
    }
    downloadCsv(`statistic-${filenamePart}-${stamp()}.csv`, header, rows);
    message.success(t('statistic.export-success'));
  };

  const metricHeader = (nameTitle: string) => [
    nameTitle,
    t('statistic.runtime.pv'),
    t('statistic.runtime.visitors'),
  ];

  const handleExportDevices = () =>
    exportRows(
      'devices',
      metricHeader(t('statistic.runtime.audience.device')),
      buildDeviceCsvRows(devices, 'device'),
    );

  const handleExportBrowsers = () =>
    exportRows(
      'browsers',
      metricHeader(t('statistic.runtime.audience.browser')),
      buildDeviceCsvRows(browsers, 'browser'),
    );

  const handleExportOs = () =>
    exportRows(
      'os',
      metricHeader(t('statistic.runtime.audience.os')),
      buildDeviceCsvRows(osList, 'os'),
    );

  const handleExportCountries = () =>
    exportRows(
      'geo-countries',
      metricHeader(t('statistic.runtime.audience.country')),
      buildGeoCsvRows(countries, 'country'),
    );

  const handleExportRegions = () =>
    exportRows(
      'geo-regions',
      metricHeader(t('statistic.runtime.audience.region')),
      buildGeoCsvRows(regions, 'region'),
    );

  const handleExportCities = () =>
    exportRows(
      'geo-cities',
      metricHeader(t('statistic.runtime.audience.city')),
      buildGeoCsvRows(cities, 'city'),
    );

  const emptyLocale = {
    emptyText: (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={t('statistic.runtime.empty')}
      />
    ),
  };

  const renderTable = (rows: any[], columns: any[], keyPrefix: string) => (
    <Table
      rowKey={(_, index) => `${keyPrefix}-${index ?? 0}`}
      size="small"
      loading={loading}
      columns={columns}
      dataSource={rows}
      pagination={{ pageSize: 10, showSizeChanger: true }}
      locale={emptyLocale}
    />
  );

  const renderPanel = (
    rows: any[],
    columns: any[],
    keyPrefix: string,
    onExport: () => void,
  ) => (
    <>
      <Space style={{ marginBottom: 12 }}>
        <Button onClick={onExport}>{t('statistic.runtime.export-csv')}</Button>
      </Space>
      {renderTable(rows, columns, keyPrefix)}
    </>
  );

  return (
    <NewContainer onTabChange={() => fetchData(range)}>
      <Alert
        type="info"
        showIcon
        message={t('statistic.runtime.audience.tips')}
        style={{ marginBottom: 16 }}
      />
      <Card style={{ marginBottom: 16 }} bodyStyle={{ paddingBottom: 12 }}>
        <Space wrap size={12}>
          <DatePicker.RangePicker
            allowClear={false}
            value={range}
            format="YYYY-MM-DD"
            onChange={handleRangeChange}
          />
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => fetchData(range)}
          >
            {t('statistic.runtime.refresh')}
          </Button>
        </Space>
      </Card>

      <Card>
        <Tabs
          activeKey={activeTab}
          onChange={(key) => setActiveTab(key as AudienceTabKey)}
          items={[
            {
              key: 'devices',
              label: t('statistic.runtime.audience.devices'),
              children: renderPanel(
                devices,
                buildMetricColumns(
                  t('statistic.runtime.audience.device'),
                  'device',
                ),
                'device',
                handleExportDevices,
              ),
            },
            {
              key: 'browsers',
              label: t('statistic.runtime.audience.browsers'),
              children: renderPanel(
                browsers,
                buildMetricColumns(
                  t('statistic.runtime.audience.browser'),
                  'browser',
                ),
                'browser',
                handleExportBrowsers,
              ),
            },
            {
              key: 'os',
              label: t('statistic.runtime.audience.os'),
              children: renderPanel(
                osList,
                buildMetricColumns(t('statistic.runtime.audience.os'), 'os'),
                'os',
                handleExportOs,
              ),
            },
            {
              key: 'countries',
              label: t('statistic.runtime.audience.geo-countries'),
              children: renderPanel(
                countries,
                buildMetricColumns(
                  t('statistic.runtime.audience.country'),
                  'country',
                ),
                'country',
                handleExportCountries,
              ),
            },
            {
              key: 'regions',
              label: t('statistic.runtime.audience.geo-regions'),
              children: renderPanel(
                regions,
                buildMetricColumns(
                  t('statistic.runtime.audience.region'),
                  'region',
                ),
                'region',
                handleExportRegions,
              ),
            },
            {
              key: 'cities',
              label: t('statistic.runtime.audience.geo-cities'),
              children: renderPanel(
                cities,
                buildMetricColumns(
                  t('statistic.runtime.audience.city'),
                  'city',
                ),
                'city',
                handleExportCities,
              ),
            },
          ]}
        />
      </Card>
    </NewContainer>
  );
};

export default StatisticAudience;
