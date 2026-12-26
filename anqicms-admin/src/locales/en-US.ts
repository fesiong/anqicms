import account from './en-US/account';
import ai from './en-US/ai';
import common from './en-US/common';
import component from './en-US/component';
import content from './en-US/content';
import dashboard from './en-US/dashboard';
import design from './en-US/design';
import menu from './en-US/menu';
import pages from './en-US/pages';
import plugin from './en-US/plugin';
import pwa from './en-US/pwa';
import setting from './en-US/setting';
import search from './en-US/search';
import statistic from './en-US/statistic';
import tool from './en-US/tool';
import website from './en-US/website';
import video from './en-US/video';
import { brandizeMessages } from '../oem/brandize';

export default brandizeMessages({
  'site.title': 'AnQiCMS',
  ...pages,
  ...menu,
  ...setting,
  ...pwa,
  ...component,
  ...dashboard,
  ...tool,
  ...website,
  ...video,
  ...account,
  ...ai,
  ...statistic,
  ...design,
  ...content,
  ...plugin,
  ...common,
  ...search,
});
