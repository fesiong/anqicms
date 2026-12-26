import { history, useIntl, useModel } from '@umijs/max';
import { SearchOutlined } from '@ant-design/icons';
import { AutoComplete, Input, InputRef } from 'antd';
import type { AutoCompleteProps } from 'antd/es/auto-complete';
import useMergedState from 'rc-util/es/hooks/useMergedState';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import routes from '../../../config/routes';
import { getRecentVisits } from '@/utils/recentVisits';
import { isShopMode } from '@/utils/shopMode';
import {
  collectSearchItems,
  type MenuRoute,
} from './menuSearch';
import {
  buildSearchEntries,
  filterSearchEntries,
  getRecentEntries,
  getRecommendedEntries,
  matchSearchEntries,
  resolveSearchOption,
  type SearchEntry,
  type SearchFilterContext,
} from './searchIndex';

import classNames from 'classnames';
import styles from './index.less';

export type HeaderSearchProps = {
  onSearch?: (value?: string) => void;
  onChange?: (value?: string) => void;
  onOpenChange?: (b: boolean) => void;
  className?: string;
  placeholder?: string;
  options?: AutoCompleteProps['options'];
  defaultOpen?: boolean;
  open?: boolean;
  defaultValue?: string;
  value?: string;
};

/** 父级标题的弱化配色，让「分类 / 功能名」在主次上分得开 */
const parentStyle: React.CSSProperties = { color: 'rgba(0, 0, 0, 0.45)' };
const separatorStyle: React.CSSProperties = {
  color: 'rgba(0, 0, 0, 0.2)',
  margin: '0 4px',
};
const hintStyle: React.CSSProperties = {
  color: 'rgba(0, 0, 0, 0.45)',
  fontSize: 12,
};

const HeaderSearch: React.FC<HeaderSearchProps> = (props) => {
  const { className, defaultValue, onOpenChange, placeholder, defaultOpen } =
    props;
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');

  const inputRef = useRef<InputRef | null>(null);

  const [value, setValue] = useMergedState<string | undefined>(defaultValue, {
    value: props.value,
    onChange: props.onChange,
  });

  const [searchMode, setSearchMode] = useMergedState(defaultOpen ?? false, {
    value: props.open,
    onChange: onOpenChange,
  });

  const [recentPaths, setRecentPaths] = useState<string[]>([]);

  const currentUser = initialState?.currentUser;
  const shopMode = isShopMode(initialState?.system);

  const filterContext: SearchFilterContext = useMemo(
    () => ({
      superAdmin:
        currentUser?.id === 1 || currentUser?.group_id === 1,
      // 缺失 currentUser 传 null：只保留 authOnly 入口（功能总目录）
      permissions: currentUser
        ? currentUser?.group?.setting?.permissions || []
        : null,
      shopMode,
    }),
    [currentUser, shopMode],
  );

  /**
   * 菜单标题按「完整层级」取 i18n（如 menu.plugin.seo.rewrite），
   * 取不到时逐级回退到「末两段 → 叶子名」，避免某个节点漏配 key 时
   * 整个搜索结果里出现裸的 menu.xxx 文案。
   */
  const resolveTitle = (names: string[]): string => {
    if (!names.length) return '';
    const candidates = ['menu.' + names.join('.')];
    if (names.length > 2) candidates.push('menu.' + names.slice(-2).join('.'));
    if (names.length > 1) candidates.push('menu.' + names[names.length - 1]);

    for (const id of candidates) {
      const text = intl.formatMessage({ id });
      if (text && text !== id) return text;
    }
    return names[names.length - 1];
  };

  const resolveMessage = (id: string): string | undefined => {
    try {
      const text = intl.formatMessage({ id });
      if (text && text !== id) return text;
    } catch (e) {
      // 缺键按无文案处理
    }
    return undefined;
  };

  // 菜单结构随语言切换而变化，重新生成索引；并在构建选项前完成权限/模式过滤。
  // 依赖用 intl.locale 而非 intl 对象本身：后者若是每次 render 的新引用，
  // 会让下面的 useEffect 反复触发，形成渲染循环。
  const filteredEntries = useMemo(() => {
    const items = collectSearchItems(
      routes as unknown as MenuRoute[],
      resolveTitle,
    );
    const entries = buildSearchEntries({
      items,
      resolveMessage,
    });
    return filterSearchEntries(entries, filterContext);
  }, [intl.locale, filterContext]);

  const keyword = (value || '').trim();

  const matchedEntries = useMemo(
    () => (keyword ? matchSearchEntries(filteredEntries, keyword) : []),
    [filteredEntries, keyword],
  );

  useEffect(() => {
    if (typeof window !== 'undefined' && window.innerWidth > 1280) {
      setSearchMode(true);
    }
  }, [filteredEntries]);

  useEffect(() => {
    if (searchMode) {
      setRecentPaths(getRecentVisits());
    }
  }, [searchMode, filteredEntries]);

  const renderLabel = (entry: SearchEntry) => {
    if (entry.path === '/plugin/index') {
      return intl.formatMessage({ id: 'search.all-features' });
    }
    if (entry.parents.length) {
      return (
        <>
          <span style={parentStyle}>{entry.parents[entry.parents.length - 1]}</span>
          <span style={separatorStyle}>/</span>
          <span>{entry.title}</span>
        </>
      );
    }
    return entry.title;
  };

  const toOption = (entry: SearchEntry) => ({
    value: entry.path,
    label: renderLabel(entry),
  });

  const options = useMemo(() => {
    const buildAllFeaturesOption = () => {
      const allEntry = resolveSearchOption('/plugin/index', filteredEntries);
      if (!allEntry) return null;
      return {
        value: allEntry.path,
        label: intl.formatMessage({ id: 'search.all-features' }),
      };
    };

    if (!keyword) {
      const recommended = getRecommendedEntries(filteredEntries, filterContext);
      const recommendedPaths = new Set(recommended.map((entry) => entry.path));
      const recent = getRecentEntries(
        recentPaths,
        filteredEntries,
        filterContext,
      ).filter((entry) => !recommendedPaths.has(entry.path));
      const recentHasAll = recent.some(
        (entry) => entry.path === '/plugin/index',
      );
      const groups: any[] = [];
      if (recommended.length) {
        groups.push({
          label: intl.formatMessage({ id: 'search.recommend' }),
          options: recommended.map(toOption),
        });
      }
      if (recent.length) {
        groups.push({
          label: intl.formatMessage({ id: 'search.recent' }),
          options: recent.map(toOption),
        });
      }
      // 推荐项里已含「全部功能」时不重复；商城模式没有推荐，这里仍保证入口可达
      if (!recommendedPaths.has('/plugin/index') && !recentHasAll) {
        const allOption = buildAllFeaturesOption();
        if (allOption) {
          groups.push({
            label: '',
            options: [allOption],
          });
        }
      }
      return groups;
    }

    if (!matchedEntries.length) {
      const noResultOption = {
        value: '__no_result__',
        disabled: true,
        label: (
          <div>
            <div>{intl.formatMessage({ id: 'search.empty.no-result' })}</div>
            <div style={hintStyle}>
              {intl.formatMessage({ id: 'search.empty.hint' })}
            </div>
          </div>
        ),
      };
      const recommended = getRecommendedEntries(filteredEntries, filterContext);
      const groups: any[] = [{ label: '', options: [noResultOption] }];
      if (recommended.length) {
        groups.push({
          label: intl.formatMessage({ id: 'search.recommend' }),
          options: recommended.map(toOption),
        });
      }
      if (!recommended.some((entry) => entry.path === '/plugin/index')) {
        const allOption = buildAllFeaturesOption();
        if (allOption) {
          groups.push({ label: '', options: [allOption] });
        }
      }
      return groups;
    }

    return matchedEntries.map(toOption);
  }, [
    keyword,
    matchedEntries,
    filteredEntries,
    filterContext,
    recentPaths,
    intl.locale,
  ]);

  const go = (entry?: SearchEntry) => {
    if (!entry) return;
    history.push(entry.path);
    setValue('');
    setSearchMode(false);
  };

  const onChangeValue = (val: string) => {
    setValue(val);
  };

  const inputClass = classNames(styles.input, {
    [styles.show]: searchMode,
  });

  return (
    <div
      className={classNames(className, styles.headerSearch)}
      onClick={() => {
        setSearchMode(true);
        if (searchMode && inputRef.current) {
          inputRef.current.focus();
        }
      }}
      onTransitionEnd={({ propertyName }) => {
        if (propertyName === 'width' && !searchMode) {
          if (onOpenChange) {
            onOpenChange(searchMode);
          }
        }
      }}
    >
      <AutoComplete
        key="AutoComplete"
        className={inputClass}
        value={value}
        options={options}
        // 已自行按标题/同义词/路径过滤，交给 antd 再用 value 过滤会把结果全筛掉
        filterOption={false}
        onChange={onChangeValue}
        onSelect={(val: string) => {
          // 必须从过滤后的 entries 解析，过滤掉的 path 即使出现在旧选项中也跳不过去
          go(resolveSearchOption(val, filteredEntries));
        }}
      >
        <Input
          ref={inputRef}
          defaultValue={defaultValue}
          aria-label={placeholder}
          placeholder={placeholder}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              // 空输入按回车不跳转（下拉里是推荐任务/最近访问，不是菜单首条结果）
              if (!keyword) {
                e.preventDefault();
                return;
              }
              const first = matchedEntries[0];
              if (first) {
                e.preventDefault();
                go(first);
              }
            }
          }}
          onBlur={() => {
            setSearchMode(false);
          }}
        />
      </AutoComplete>
      <SearchOutlined
        className={styles.searchIcon}
        key="Icon"
        style={{
          cursor: 'pointer',
        }}
      />
    </div>
  );
};

export default HeaderSearch;
