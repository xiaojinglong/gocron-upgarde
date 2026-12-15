<template>
<el-container>
  <el-main>
    <el-form class="console-filters" :inline="true" @submit.prevent="submitSearch">
      <el-row>
        <el-form-item label="任务ID">
          <el-input v-model.trim="searchParams.id"></el-input>
        </el-form-item>
        <el-form-item label="任务名称">
          <el-input v-model.trim="searchParams.name"></el-input>
        </el-form-item>
        <el-form-item label="标签">
          <el-input v-model.trim="searchParams.tag"></el-input>
        </el-form-item>
      </el-row>
      <el-row>
        <el-form-item label="执行方式">
          <el-select v-model.trim="searchParams.protocol" :empty-values="[null, undefined]">
            <el-option label="全部" value=""></el-option>
            <el-option
              v-for="item in protocolList"
              :key="item.value"
              :label="item.label"
              :value="item.value">
            </el-option>
          </el-select>
        </el-form-item>
        <el-form-item label="任务节点">
          <el-select v-model.trim="searchParams.host_id" :empty-values="[null, undefined]">
            <el-option label="全部" value=""></el-option>
            <el-option
              v-for="item in hosts"
              :key="item.id"
              :label="item.alias + ' - ' + item.name + ':' + item.port "
              :value="item.id">
            </el-option>
          </el-select>
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model.trim="searchParams.status" :empty-values="[null, undefined]">
            <el-option label="全部" value=""></el-option>
            <el-option
              v-for="item in statusList"
              :key="item.value"
              :label="item.label"
              :value="item.value">
            </el-option>
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" native-type="submit">搜索</el-button>
          <el-button @click="resetSearch">重置</el-button>
        </el-form-item>
      </el-row>
    </el-form>
    <el-row justify="end">
      <el-col :span="2">
        <el-button type="primary" @click="toEdit(null)" v-if="this.$store.getters.user.isAdmin">新增</el-button>
      </el-col>
      <el-col :span="2">
        <el-button type="info" @click="refresh">刷新</el-button>
      </el-col>
      <el-col :span="2">
        <el-button @click="$router.push({ name: 'task-log' })">任务日志</el-button>
      </el-col>
    </el-row>
    <el-pagination
      background
      layout="prev, pager, next, sizes, total"
      :total="taskTotal"
      :page-size="searchParams.page_size"
      :current-page="searchParams.page"
      @size-change="changePageSize"
      @current-change="changePage"
      @prev-click="changePage"
      @next-click="changePage">
    </el-pagination>
    <el-table
      :data="tasks"
      tooltip-effect="dark"
      border
      style="width: 100%">
      <el-table-column type="expand">
        <template #default="scope">
          <el-form label-position="left" inline class="demo-table-expand">
            <el-form-item label="任务创建时间:">
              {{ $formatTime(scope.row.created) }} <br>
            </el-form-item>
            <el-form-item label="任务类型:">
              {{ formatLevel(scope.row.level) }} <br>
            </el-form-item>
            <el-form-item label="单实例运行:">
               {{ formatMulti(scope.row.multi) }} <br>
            </el-form-item>
            <el-form-item label="超时时间:">
              {{ formatTimeout(scope.row.timeout) }} <br>
            </el-form-item>
            <el-form-item label="重试次数:">
              {{scope.row.retry_times}} <br>
            </el-form-item>
            <el-form-item label="重试间隔:">
              {{ formatRetryTimesInterval(scope.row.retry_interval) }}
            </el-form-item> <br>
            <el-form-item label="任务节点">
              <div v-for="item in scope.row.hosts" :key="item.host_id">
                {{item.alias}} - {{item.name}}:{{item.port}} <br>
              </div>
            </el-form-item> <br>
            <el-form-item label="命令:" style="width: 100%">
              {{scope.row.command}}
            </el-form-item> <br>
            <el-form-item label="备注" style="width: 100%">
              {{scope.row.remark}}
            </el-form-item>
          </el-form>
        </template>
      </el-table-column>
      <el-table-column
        prop="id"
        label="任务ID">
      </el-table-column>
      <el-table-column
        prop="name"
        label="任务名称"
      width="150">
      </el-table-column>
      <el-table-column
        prop="tag"
        label="标签">
      </el-table-column>
      <el-table-column
        prop="spec"
        label="cron表达式"
      width="120">
      </el-table-column>
      <el-table-column label="下次执行时间" width="160">
        <template #default="scope">
          {{ $formatTime(scope.row.next_run_time) }}
        </template>
      </el-table-column>
      <el-table-column
        prop="protocol"
        :formatter="formatProtocol"
        label="执行方式">
      </el-table-column>
      <el-table-column
        label="状态" v-if="this.isAdmin">
          <template #default="scope">
            <el-switch
              v-if="scope.row.level === 1"
              :model-value="scope.row.status"
              :active-value="1"
              :inactive-value="0"
              :loading="pendingStatus.has(scope.row.id)"
              active-color="#13ce66"
              @update:model-value="changeStatus(scope.row.id, $event)"
              inactive-color="#ff4949">
            </el-switch>
          </template>
      </el-table-column>
      <el-table-column label="状态" v-else>
        <template #default="scope">
          <el-switch
            v-if="scope.row.level === 1"
            :model-value="scope.row.status"
            :active-value="1"
            :inactive-value="0"
            active-color="#13ce66"
            :disabled="true"
            inactive-color="#ff4949">
          </el-switch>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="220" v-if="this.isAdmin">
        <template #default="scope">
          <el-row>
            <el-button type="primary" @click="toEdit(scope.row)">编辑</el-button>
            <el-button type="success" @click="runTask(scope.row)">手动执行</el-button>
          </el-row>
          <br>
          <el-row>
            <el-button type="info" @click="jumpToLog(scope.row)">查看日志</el-button>
            <el-button type="danger" @click="remove(scope.row)">删除</el-button>
          </el-row>
        </template>
      </el-table-column>
    </el-table>
  </el-main>
</el-container>
</template>

<script>
import taskService from '../../api/task'
import listSearch from '../../utils/listSearch'

export default {
  name: 'task-list',
  mixins: [listSearch({id: String, protocol: String, name: String, tag: String, host_id: Number, status: String})],
  data () {
    return {
      tasks: [],
      hosts: [],
      taskTotal: 0,
      pendingStatus: new Set(),
      searchParams: {
        page_size: 20,
        page: 1,
        id: '',
        protocol: '',
        name: '',
        tag: '',
        host_id: '',
        status: ''
      },
      isAdmin: this.$store.getters.user.isAdmin,
      protocolList: [
        {
          value: '1',
          label: 'http'
        },
        {
          value: '2',
          label: 'shell'
        }
      ],
      statusList: [
        {
          value: '2',
          label: '激活'
        },
        {
          value: '1',
          label: '停止'
        }
      ]
    }
  },
  methods: {
    formatLevel (value) {
      if (value === 1) {
        return '主任务'
      }
      return '子任务'
    },
    formatTimeout (value) {
      if (value > 0) {
        return value + '秒'
      }
      return '系统默认（HTTP 300 秒 / Shell 86400 秒）'
    },
    formatRetryTimesInterval (value) {
      if (value > 0) {
        return value + '秒'
      }
      return '系统默认'
    },
    formatMulti (value) {
      if (value > 0) {
        return '否'
      }
      return '是'
    },
    async changeStatus (id, status) {
      if (this.pendingStatus.has(id)) return
      this.pendingStatus.add(id)
      try {
        const accepted = await (status ? taskService.enable(id) : taskService.disable(id))
        const row = this.tasks.find(task => task.id === id)
        if (accepted && row) row.status = status
      } finally {
        this.pendingStatus.delete(id)
      }
    },
    formatProtocol (row, col) {
      if (row[col.property] === 2) {
        return 'shell'
      }
      if (row.http_method === 1) {
        return 'http-get'
      }
      return 'http-post'
    },
    search (callback = null) {
      taskService.list(this.listSearchApplied, (tasks, hosts) => {
        this.tasks = tasks.data
        this.taskTotal = tasks.total
        this.hosts = hosts
        if (callback) {
          callback()
        }
      })
    },
    runTask (item) {
      this.$appConfirm(() => {
        taskService.run(item.id, (data, code, message) => {
          this.$message.success(message || '任务已受理')
        })
      }, true)
    },
    remove (item) {
      this.$appConfirm(() => {
        taskService.remove(item.id, () => {
          this.refresh()
        })
      })
    },
    jumpToLog (item) {
      this.$router.push(`/task/log?task_id=${item.id}`)
    },
    refresh () {
      this.search(() => {
        this.$message.success('刷新成功')
      })
    },
    toEdit (item) {
      let path = ''
      if (item === null) {
        path = '/task/create'
      } else {
        path = `/task/edit/${item.id}`
      }
      this.$router.push(path)
    }
  }
}
</script>
<style scoped>
  .demo-table-expand {
    font-size: 0;
  }
  .demo-table-expand label {
    width: 90px;
    color: #99a9bf;
  }
  .demo-table-expand .el-form-item {
    margin-right: 0;
    margin-bottom: 0;
    width: 50%;
  }
</style>
