import account from './ru-RU/account';
import ai from './ru-RU/ai';
import common from './ru-RU/common';
import component from './ru-RU/component';
import content from './ru-RU/content';
import dashboard from './ru-RU/dashboard';
import design from './ru-RU/design';
import menu from './ru-RU/menu';
import pages from './ru-RU/pages';
import plugin from './ru-RU/plugin';
import pwa from './ru-RU/pwa';
import setting from './ru-RU/setting';
import search from './ru-RU/search';
import statistic from './ru-RU/statistic';
import tool from './ru-RU/tool';
import website from './ru-RU/website';
import video from './ru-RU/video';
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